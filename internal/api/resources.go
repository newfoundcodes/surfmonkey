package api

import (
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/bundled"
	"github.com/newfoundcodes/surfmonkey/internal/config"
	"github.com/newfoundcodes/surfmonkey/internal/guards"
	"github.com/newfoundcodes/surfmonkey/internal/jobs"
	"github.com/newfoundcodes/surfmonkey/internal/openapi"
)

// guardOptions derives the watched paths and thresholds of the resource
// guard from the configuration; a reload applies them to the running guard.
func (s *Server) guardOptions(cfg *config.Config) guards.Options {
	g := cfg.Limits.Guards
	// The engine creates its own temporary directory when none is
	// configured; that one is ours to measure. The temporary directory of
	// the system is only watched for free space.
	downloads, ownDownloads := s.engine.DownloadDir(), true
	if strings.TrimSpace(downloads) == "" {
		downloads, ownDownloads = cfg.Browser.DownloadDir, cfg.Browser.DownloadDir != ""
	}
	if strings.TrimSpace(downloads) == "" {
		downloads = os.TempDir()
	}
	browserDir := ""
	if bundled.Available() {
		browserDir = bundled.Dir(cfg.Browser.BundleDir)
	}
	paths := guards.DefaultPaths(downloads, cfg.ResolvedDataDir(), browserDir)
	for i := range paths {
		paths[i].Usage = paths[i].Name == "data" || (paths[i].Name == "downloads" && ownDownloads)
		if paths[i].Name == "shm" {
			// Shared memory has its own byte threshold and no percentage one.
			paths[i].MinFreeBytes = g.MinFreeShmBytes
			if g.MinFreeShmBytes == 0 {
				paths[i].MinFreeBytes = -1
			}
			paths[i].MinFreePercent = -1
		}
	}
	for _, p := range g.Paths {
		if strings.TrimSpace(p) != "" {
			paths = append(paths, guards.Path{Name: p, Path: os.ExpandEnv(p)})
		}
	}
	return guards.Options{
		Paths:          paths,
		MinFreeBytes:   g.MinFreeDiskBytes,
		MinFreePercent: g.MinFreeDiskPercent,
		MaxBrowserRSS:  g.MaxBrowserRssMb << 20,
	}
}

// newGuard builds the resource guard from the configuration.
func (s *Server) newGuard(cfg *config.Config) *guards.Guard {
	if !cfg.Limits.Guards.Enabled {
		return nil
	}
	o := s.guardOptions(cfg)
	o.Interval = cfg.Limits.Guards.Interval.Std()
	o.BrowserRSS = func() int64 {
		var total int64
		for _, i := range s.engine.Instances() {
			total += i.RSSBytes()
		}
		return total
	}
	o.OnSample = s.publishGuardSample
	o.Logger = s.log
	return guards.New(o)
}

// publishGuardSample copies a sample into the disk gauges.
func (s *Server) publishGuardSample(st guards.Status) {
	if s.mDiskFree == nil {
		return
	}
	for _, d := range st.Disks {
		if d.Error != "" {
			continue
		}
		s.mDiskFree.Set(float64(d.FreeBytes), d.Name)
		s.mDiskTotal.Set(float64(d.TotalBytes), d.Name)
		if d.Name == "downloads" || d.Name == "data" {
			s.mDirUsed.Set(float64(d.UsedBytes), d.Name)
			s.mDirFiles.Set(float64(d.Files), d.Name)
		}
	}
}

// jobHooks feeds the job and webhook metrics.
func (s *Server) jobHooks() jobs.Hooks {
	return jobs.Hooks{
		Started: func(_ *jobs.Job, queued time.Duration) { s.mJobQueueWait.Observe(queued.Seconds()) },
		Finished: func(job *jobs.Job, ran time.Duration) {
			s.mJobRun.Observe(ran.Seconds(), job.Type, string(job.Status))
			s.mJobsFinished.Inc(job.Type, string(job.Status))
		},
		Webhook: func(_ *jobs.Job, _ int, outcome string, _ time.Duration) { s.mWebhooks.Inc(outcome) },
	}
}

// resourcesOK reports whether the guard allows new work.
func (s *Server) resourcesOK() bool {
	return s.guard == nil || s.guard.OK()
}

// guardRetryAfter is the Retry-After hint while resources are short.
const guardRetryAfter = 15

// refuseIfExhausted rejects new work while a resource guard is tripped.
func (s *Server) refuseIfExhausted(c *Ctx) error {
	if s.resourcesOK() {
		return nil
	}
	reasons := s.guard.Reasons()
	c.W.Header().Set("Retry-After", strconv.Itoa(guardRetryAfter))
	return Errorf(http.StatusServiceUnavailable, "insufficient_resources", "new browser work is refused until resources recover: %s", strings.Join(reasons, "; ")).WithDetails(map[string]any{"reasons": reasons})
}

// isNewWork tells whether an operation starts fresh browser work (one-shot
// renders, new sessions and pages, job submissions) as opposed to acting on
// a session that already exists, which stays allowed while draining or
// short on resources so clients can finish and clean up.
func isNewWork(op openapi.Op, path string) bool {
	switch op.ID {
	case "createSession", "createPage", "createJob", "runBatch", "automate":
		return true
	}
	return op.Heavy && !strings.HasPrefix(path, "/api/v1/sessions/")
}

// ResourcesResponse is the guard status for the admin API.
type ResourcesResponse struct {
	Enabled bool           `json:"enabled" doc:"Resource guards are configured."`
	Status  *guards.Status `json:"status,omitempty" doc:"Last sample."`
}

func (s *Server) registerResourceRoutes(r *Router) {
	tag := []string{"Admin"}
	r.Handle("GET", "/api/v1/admin/resources", func(c *Ctx) error {
		resp := ResourcesResponse{Enabled: s.guard != nil}
		if s.guard != nil {
			st := s.guard.Status()
			resp.Status = &st
		}
		return c.OK(resp)
	}, openapi.Op{ID: "adminResources", Summary: "Resource guard status", Description: "Free disk under the watched directories, shared memory and browser memory as last sampled, with the thresholds and whether a guard is tripped. A tripped guard makes /readyz fail and new browser work answer 503 insufficient_resources.", Tags: tag, Admin: true, Responses: []openapi.Resp{{Status: 200, Description: "Status.", Body: ResourcesResponse{}}}})
	r.Handle("POST", "/api/v1/admin/resources/sample", func(c *Ctx) error {
		if s.guard == nil {
			return c.OK(ResourcesResponse{Enabled: false})
		}
		st := s.guard.Sample()
		return c.OK(ResourcesResponse{Enabled: true, Status: &st})
	}, openapi.Op{ID: "adminSampleResources", Summary: "Sample resources now", Description: "Takes a fresh sample instead of waiting for the next interval; useful after freeing disk space.", Tags: tag, Admin: true, Responses: []openapi.Resp{{Status: 200, Description: "Fresh sample.", Body: ResourcesResponse{}}}})
}
