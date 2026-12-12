package api

import (
	"context"
	"runtime"
	"runtime/debug"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/browser"
	"github.com/newfoundcodes/surfmonkey/internal/config"
	"github.com/newfoundcodes/surfmonkey/internal/openapi"
)

// AdminConfigResponse exposes the effective configuration.
type AdminConfigResponse struct {
	Config     *config.Config `json:"config" doc:"Effective configuration with secrets masked."`
	ConfigFile string         `json:"configFile,omitempty" doc:"Configuration file that was loaded."`
	Executable string         `json:"browserExecutable" doc:"Resolved browser binary."`
}

// AdminSessionsResponse lists every session including ephemeral ones.
type AdminSessionsResponse struct {
	Sessions []browser.SessionInfo `json:"sessions" doc:"Sessions."`
	Count    int                   `json:"count" doc:"Number of sessions."`
}

// BrowserPoolResponse describes the pool.
type BrowserPoolResponse struct {
	Instances []browser.InstanceInfo `json:"instances" doc:"Browser processes."`
	Healthy   bool                   `json:"healthy" doc:"At least one process answers."`
	Stats     browser.StatsSnapshot  `json:"stats" doc:"Engine counters."`
}

// TargetsResponse lists browser targets.
type TargetsResponse struct {
	Targets []browser.TargetInfo `json:"targets" doc:"Targets."`
	Count   int                  `json:"count" doc:"Number of targets."`
}

// GCResponse reports a garbage collection.
type GCResponse struct {
	HeapBeforeBytes uint64 `json:"heapBeforeBytes" doc:"Heap before."`
	HeapAfterBytes  uint64 `json:"heapAfterBytes" doc:"Heap after."`
	DurationMs      int64  `json:"durationMs" doc:"Time taken."`
}

func (s *Server) registerAdminRoutes(r *Router) {
	if s.cfg.Security.DisableAdminAPI {
		return
	}
	tag := []string{"Admin"}
	r.Handle("GET", "/api/v1/admin/config", s.handleAdminConfig, openapi.Op{ID: "adminConfig", Summary: "Show the effective configuration", Description: "Secrets are masked.", Tags: tag, Admin: true, Responses: []openapi.Resp{{Status: 200, Description: "Configuration.", Body: AdminConfigResponse{}}}})
	r.Handle("GET", "/api/v1/admin/sessions", s.handleAdminSessions, openapi.Op{ID: "adminSessions", Summary: "List every session", Description: "Includes the ephemeral sessions created by one-shot requests.", Tags: tag, Admin: true, Responses: []openapi.Resp{{Status: 200, Description: "Sessions.", Body: AdminSessionsResponse{}}}})
	r.Handle("DELETE", "/api/v1/admin/sessions", s.handleAdminCloseSessions, openapi.Op{ID: "adminCloseSessions", Summary: "Close every session", Tags: tag, Admin: true, Responses: []openapi.Resp{{Status: 200, Description: "Closed sessions.", Body: CountResult{}}}})
	r.Handle("POST", "/api/v1/admin/sessions/reap", s.handleAdminReap, openapi.Op{ID: "adminReap", Summary: "Reap expired sessions now", Tags: tag, Admin: true, Responses: []openapi.Resp{{Status: 200, Description: "Reaped sessions.", Body: CountResult{}}}})
	r.Handle("GET", "/api/v1/admin/browser", s.handleAdminBrowser, openapi.Op{ID: "adminBrowser", Summary: "Describe the browser pool", Tags: tag, Admin: true, Responses: []openapi.Resp{{Status: 200, Description: "Pool.", Body: BrowserPoolResponse{}}}})
	r.Handle("POST", "/api/v1/admin/browser/restart", s.handleAdminRestart, openapi.Op{ID: "adminRestartBrowser", Summary: "Restart the browser processes", Description: "Closes every session and recycles each Chromium process.", Tags: tag, Admin: true, Responses: []openapi.Resp{{Status: 200, Description: "Pool after the restart.", Body: BrowserPoolResponse{}}}})
	r.Handle("GET", "/api/v1/admin/browser/targets", s.handleAdminTargets, openapi.Op{ID: "adminTargets", Summary: "List browser targets", Description: "Every target (pages, workers, iframes) known to the browser processes.", Tags: tag, Admin: true, Responses: []openapi.Resp{{Status: 200, Description: "Targets.", Body: TargetsResponse{}}}})
	s.registerCacheRoutes(r)
	r.Handle("POST", "/api/v1/admin/jobs/purge", s.handleAdminPurgeJobs, openapi.Op{ID: "adminPurgeJobs", Summary: "Purge finished jobs", Tags: tag, Admin: true, Responses: []openapi.Resp{{Status: 200, Description: "Purged jobs.", Body: CountResult{}}}})
	r.Handle("POST", "/api/v1/admin/gc", s.handleAdminGC, openapi.Op{ID: "adminGc", Summary: "Run garbage collection", Tags: tag, Admin: true, Responses: []openapi.Resp{{Status: 200, Description: "Memory before and after.", Body: GCResponse{}}}})
	s.registerDrainRoutes(r)
	s.registerResourceRoutes(r)
	s.registerTenantRoutes(r)
	s.registerBreakerRoutes(r)
	s.registerKeyRoutes(r)
	s.registerReloadRoute(r)
	s.registerSnapshotRoutes(r)
	r.Handle("GET", "/api/v1/admin/metrics", s.handleMetrics, openapi.Op{ID: "adminMetrics", Summary: "Prometheus metrics (admin)", Description: "Same output as the metrics endpoint, always protected by the admin key.", Tags: tag, Admin: true, Responses: []openapi.Resp{{Status: 200, Description: "Metrics.", ContentType: "text/plain; version=0.0.4"}}})
}

func (s *Server) handleAdminConfig(c *Ctx) error {
	return c.OK(AdminConfigResponse{Config: s.effectiveConfig().Redacted(), ConfigFile: s.configPath, Executable: s.engine.ExecPath()})
}

func (s *Server) handleAdminSessions(c *Ctx) error {
	sessions := s.engine.Sessions.List(true)
	infos := make([]browser.SessionInfo, 0, len(sessions))
	for _, sess := range sessions {
		infos = append(infos, sess.Info())
	}
	return c.OK(AdminSessionsResponse{Sessions: infos, Count: len(infos)})
}

func (s *Server) handleAdminCloseSessions(c *Ctx) error {
	return c.OK(CountResult{Count: s.engine.Sessions.CloseAll("closed by admin")})
}

func (s *Server) handleAdminReap(c *Ctx) error {
	return c.OK(CountResult{Count: s.engine.Sessions.Reap()})
}

func (s *Server) pool() BrowserPoolResponse {
	instances := s.engine.Instances()
	infos := make([]browser.InstanceInfo, 0, len(instances))
	for _, i := range instances {
		infos = append(infos, i.Info())
	}
	return BrowserPoolResponse{Instances: infos, Healthy: s.engine.Healthy(), Stats: s.engine.Stats.Snapshot()}
}

func (s *Server) handleAdminBrowser(c *Ctx) error { return c.OK(s.pool()) }

func (s *Server) handleAdminRestart(c *Ctx) error {
	ctx, cancel := context.WithTimeout(c.R.Context(), 2*s.cfg.Browser.StartupTimeout.Std())
	defer cancel()
	if err := s.engine.RestartAll(ctx); err != nil {
		return err
	}
	return c.OK(s.pool())
}

func (s *Server) handleAdminTargets(c *Ctx) error {
	targets, err := s.engine.Targets(c.R.Context())
	if err != nil {
		return err
	}
	return c.OK(TargetsResponse{Targets: targets, Count: len(targets)})
}

func (s *Server) handleAdminPurgeJobs(c *Ctx) error {
	if s.jobs == nil {
		return Errorf(501, "unsupported", "jobs are disabled")
	}
	return c.OK(CountResult{Count: s.jobs.Purge(time.Now().Add(365 * 24 * time.Hour))})
}

func (s *Server) handleAdminGC(c *Ctx) error {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	start := time.Now()
	runtime.GC()
	debug.FreeOSMemory()
	runtime.ReadMemStats(&after)
	return c.OK(GCResponse{HeapBeforeBytes: before.HeapAlloc, HeapAfterBytes: after.HeapAlloc, DurationMs: time.Since(start).Milliseconds()})
}
