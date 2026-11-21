package api

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"

	"github.com/newfoundcodes/surfmonkey/internal/config"
)

// TestAPIJobsSharedQueue runs two servers on one Redis queue: a job
// submitted to one is run by the other and readable from both.
func TestAPIJobsSharedQueue(t *testing.T) {
	mr := miniredis.RunT(t)
	results := t.TempDir()
	shared := func(name string, workers int) func(*config.Config) {
		return func(c *config.Config) {
			c.Server.NodeName = name
			c.Jobs.Workers = workers
			c.Jobs.Queue = config.JobQueueConfig{Backend: "redis", Redis: config.RedisConnection{Address: mr.Addr(), Timeout: config.Duration(2 * time.Second)}, KeyPrefix: "apitest:jobs:", Group: "workers", Lease: config.Duration(5 * time.Second)}
			c.Jobs.Results = config.ResultsConfig{Backend: "dir", Dir: results, PresignTTL: config.Duration(time.Hour)}
		}
	}
	front := startAPIWith(t, shared("front", 0)) // accepts jobs, runs none
	front.srv.jobs.SetGate(func() error { return errors.New("front door only") })
	worker := startAPIWith(t, shared("worker", 2))

	job := front.json("POST", "/api/v1/jobs", map[string]any{"type": "screenshot", "request": map[string]any{"url": front.site, "format": "png"}}, 202)
	id := job["id"].(string)
	if job["node"] != "front" || job["status"] != "queued" {
		t.Fatalf("accepted job: %v", job)
	}
	var done map[string]any
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		done = worker.json("GET", "/api/v1/jobs/"+id, nil, 200)
		if done["status"] == "succeeded" || done["status"] == "failed" {
			break
		}
	}
	if done["status"] != "succeeded" || done["node"] != "worker" || done["resultStore"] != "dir" {
		t.Fatalf("job after run: %v", done)
	}
	// Both nodes serve the document and the binary result.
	if viaFront := front.json("GET", "/api/v1/jobs/"+id, nil, 200); viaFront["node"] != "worker" {
		t.Fatalf("front view: %v", viaFront)
	}
	resp, data := front.do("GET", "/api/v1/jobs/"+id+"/result", nil)
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "image/png" || len(data) < 100 {
		t.Fatalf("result via front: %d %s %d", resp.StatusCode, resp.Header.Get("Content-Type"), len(data))
	}
	list := front.json("GET", "/api/v1/jobs", nil, 200)
	if list["count"].(float64) < 1 {
		t.Fatalf("list via front: %v", list)
	}
	stats := worker.json("GET", "/api/v1/jobs/stats", nil, 200)
	if stats["store"] != "redis" || stats["cluster"] == nil || stats["cluster"].(map[string]any)["node"] != "worker" {
		t.Fatalf("stats: %v", stats)
	}
	caps := worker.json("GET", "/api/v1/capabilities", nil, 200)
	if caps["jobStore"] != "redis" || !strings.Contains(mustJSONString(caps["features"]), "distributed-jobs") {
		t.Fatalf("capabilities: %v %v", caps["jobStore"], caps["features"])
	}
	// Deleting through the front removes it for the worker too.
	front.json("DELETE", "/api/v1/jobs/"+id, nil, 200)
	worker.json("GET", "/api/v1/jobs/"+id, nil, 404)
}
