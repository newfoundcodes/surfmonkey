package api

import (
	"context"
	"net/http"

	"github.com/newfoundcodes/surfmonkey/internal/browser"
	"github.com/newfoundcodes/surfmonkey/internal/openapi"
)

// TraceRequest records a trace.
type TraceRequest = browser.TraceOptions

// registerPageDiagnosticsRoutes registers the routes of a page for performance, traces, coverage, heap snapshots and recordings.
func (s *Server) registerPageDiagnosticsRoutes(r *Router) {
	diag := []string{"Diagnostics"}
	P := pagePath

	r.Handle("GET", P+"/performance", s.handlePagePerformance, openapi.Op{ID: "pagePerformance", Summary: "Get performance metrics", Tags: diag, Responses: []openapi.Resp{{Status: 200, Description: "Metrics.", Body: browser.PerformanceMetrics{}}}})
	r.Handle("GET", P+"/accessibility", s.handlePageAccessibility, openapi.Op{ID: "pageAccessibility", Summary: "Get the accessibility tree", Tags: diag, Params: []openapi.Param{{Name: "depth", Type: "integer", Description: "Maximum depth."}, {Name: "interestingOnly", Type: "boolean", Description: "Skip ignored nodes."}, {Name: "nested", Type: "boolean", Description: "Nested tree."}}, Responses: []openapi.Resp{{Status: 200, Description: "Nodes.", Body: []*browser.AXNode{}}}})
	r.Handle("POST", P+"/tracing/start", s.handleTraceStart, openapi.Op{ID: "startTracing", Summary: "Start a performance trace", Tags: diag, Request: browser.TraceOptions{}, RequestOptional: true, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Started.", Body: OKResult{}}}})
	r.Handle("POST", P+"/tracing/stop", s.handleTraceStop, openapi.Op{ID: "stopTracing", Summary: "Stop the trace and download it", Description: "Returns a Chrome trace JSON document loadable in chrome://tracing or Perfetto.", Tags: diag, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Trace.", ContentType: "application/json"}}})
	r.Handle("POST", P+"/tracing", s.handleTrace, openapi.Op{ID: "trace", Summary: "Record a trace for a fixed duration", Tags: diag, Request: browser.TraceOptions{}, RequestOptional: true, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Trace.", ContentType: "application/json"}}})
	r.Handle("POST", P+"/coverage/start", s.handleCoverageStart, openapi.Op{ID: "startCoverage", Summary: "Start JavaScript and CSS coverage", Description: "Begins tracking which script functions execute and which CSS rules are used. Interact with the page, then stop to get a per-resource report with covered and unused ranges.", Tags: diag, Request: browser.CoverageOptions{}, RequestOptional: true, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Started.", Body: OKResult{}}, {Status: 409, Description: "Already collecting.", Body: Problem{}}}})
	r.Handle("POST", P+"/coverage/stop", s.handleCoverageStop, openapi.Op{ID: "stopCoverage", Summary: "Stop coverage and get the report", Tags: diag, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Coverage report.", Body: browser.CoverageReport{}}, {Status: 409, Description: "Not collecting.", Body: Problem{}}}})
	r.Handle("POST", P+"/heap-snapshot", s.handleHeapSnapshot, openapi.Op{ID: "heapSnapshot", Summary: "Take a V8 heap snapshot", Description: "Returns a .heapsnapshot JSON document that Chrome DevTools' Memory panel can load. Snapshots of large pages can be tens of megabytes.", Tags: diag, Request: browser.HeapSnapshotOptions{}, RequestOptional: true, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Heap snapshot.", ContentType: "application/json"}}})
	r.Handle("GET", P+"/heap", s.handleHeapUsage, openapi.Op{ID: "heapUsage", Summary: "Get JavaScript heap usage", Tags: diag, Responses: []openapi.Resp{{Status: 200, Description: "Heap sizes.", Body: browser.HeapUsage{}}}})
	r.Handle("POST", P+"/recording/start", s.handleRecordingStart, openapi.Op{ID: "startRecording", Summary: "Start a screen recording", Tags: diag, Request: browser.RecordingOptions{}, RequestOptional: true, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Started.", Body: OKResult{}}, {Status: 501, Description: "Unsupported by the browser.", Body: Problem{}}}})
	r.Handle("POST", P+"/recording/stop", s.handleRecordingStop, openapi.Op{ID: "stopRecording", Summary: "Stop the recording and download it", Tags: diag, Heavy: true, Params: []openapi.Param{{Name: "encoding", Enum: []string{"binary", "base64", "json"}, Description: "Response encoding."}}, Responses: []openapi.Resp{{Status: 200, Description: "The video, MP4 or WebM as the browser wrote it (see the Content-Type).", Binary: true, BinaryTypes: []string{"video/mp4", "video/webm"}, Body: CaptureEnvelope{}}}})
	r.Handle("POST", P+"/recording", s.handleRecording, openapi.Op{ID: "pageRecord", Summary: "Record for a fixed duration", Tags: diag, Request: browser.RecordingOptions{}, RequestOptional: true, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "The video, MP4 or WebM as the browser wrote it (see the Content-Type).", Binary: true, BinaryTypes: []string{"video/mp4", "video/webm"}, Body: CaptureEnvelope{}}, {Status: 501, Description: "Recording unsupported by the browser.", Body: Problem{}}}})
}

func (s *Server) handleCoverageStart(c *Ctx) error {
	var o browser.CoverageOptions
	if err := c.Bind(&o, true); err != nil {
		return err
	}
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		return OKResult{OK: true}, pg.StartCoverage(ctx, o)
	})
}

func (s *Server) handleCoverageStop(c *Ctx) error {
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) { return pg.StopCoverage(ctx) })
}

func (s *Server) handleHeapSnapshot(c *Ctx) error {
	var o browser.HeapSnapshotOptions
	if err := c.Bind(&o, true); err != nil {
		return err
	}
	pg, err := c.page()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(c.R.Context(), s.cfg.Server.RequestTimeout.Std())
	defer cancel()
	data, err := pg.HeapSnapshot(ctx, o)
	if err != nil {
		return err
	}
	c.W.Header().Set("Content-Type", "application/json")
	c.W.Header().Set("Content-Disposition", `attachment; filename="page.heapsnapshot"`)
	c.W.WriteHeader(http.StatusOK)
	_, err = c.W.Write(data)
	return err
}

func (s *Server) handleHeapUsage(c *Ctx) error {
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) { return pg.HeapUsage(ctx) })
}

func (s *Server) handlePagePerformance(c *Ctx) error {
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) { return pg.Performance(ctx) })
}

func (s *Server) handlePageAccessibility(c *Ctx) error {
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		depth, _ := c.QueryInt("depth", 0)
		interesting, _ := c.QueryBool("interestingOnly", false)
		nested, _ := c.QueryBool("nested", false)
		return pg.AccessibilityTree(ctx, depth, interesting, nested)
	})
}

func (s *Server) handleTraceStart(c *Ctx) error {
	var o browser.TraceOptions
	if err := c.Bind(&o, true); err != nil {
		return err
	}
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		return OKResult{OK: true}, pg.StartTracing(ctx, o)
	})
}

func (s *Server) writeTrace(c *Ctx, data []byte) error {
	c.W.Header().Set("Content-Type", "application/json")
	c.W.Header().Set("Content-Disposition", `attachment; filename="trace.json"`)
	c.W.WriteHeader(http.StatusOK)
	_, err := c.W.Write(data)
	return err
}

func (s *Server) handleTraceStop(c *Ctx) error {
	pg, err := c.page()
	if err != nil {
		return err
	}
	data, err := pg.StopTracing(c.R.Context())
	if err != nil {
		return err
	}
	return s.writeTrace(c, data)
}

func (s *Server) handleTrace(c *Ctx) error {
	var o browser.TraceOptions
	if err := c.Bind(&o, true); err != nil {
		return err
	}
	pg, err := c.page()
	if err != nil {
		return err
	}
	data, err := pg.Trace(c.R.Context(), o)
	if err != nil {
		return err
	}
	return s.writeTrace(c, data)
}

func (s *Server) handleRecordingStart(c *Ctx) error {
	var o browser.RecordingOptions
	if err := c.Bind(&o, true); err != nil {
		return err
	}
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		return OKResult{OK: true}, pg.StartRecording(ctx, o)
	})
}

func (s *Server) handleRecordingStop(c *Ctx) error {
	pg, err := c.page()
	if err != nil {
		return err
	}
	cap, err := pg.StopRecording(c.R.Context())
	if err != nil {
		return err
	}
	return c.Capture(cap, "", nil, "recording")
}

func (s *Server) handleRecording(c *Ctx) error {
	var o browser.RecordingOptions
	if err := c.Bind(&o, true); err != nil {
		return err
	}
	pg, err := c.page()
	if err != nil {
		return err
	}
	cap, err := pg.Record(c.R.Context(), o)
	if err != nil {
		return err
	}
	return c.Capture(cap, "", nil, "recording")
}
