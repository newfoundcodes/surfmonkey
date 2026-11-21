package api

import (
	"net/http"
	"net/http/pprof"
	"strings"

	"github.com/newfoundcodes/surfmonkey/internal/openapi"
)

// Go's profiling endpoints, served to admins under /debug/pprof when
// telemetry.pprof.enabled is on. They go through the normal route handler,
// so authentication, the audit log and request logging apply; they stay
// out of the OpenAPI document. `surfmonkey profile` is the client.

func (s *Server) registerPprofRoutes(r *Router) {
	if !s.cfg.Telemetry.Pprof.Enabled || s.cfg.Security.DisableAdminAPI {
		return
	}
	op := func(id string) openapi.Op {
		return openapi.Op{ID: id, Summary: "Go profiling", Tags: []string{"Admin"}, Admin: true, Internal: true}
	}
	r.Handle("GET", "/debug/pprof/", s.handlePprof, op("pprofIndex"))
	r.Handle("GET", "/debug/pprof/{profile}", s.handlePprof, op("pprofProfile"))
	// pprof.Symbol accepts POST bodies of addresses.
	r.Handle("POST", "/debug/pprof/symbol", s.handlePprof, op("pprofSymbol"))
}

// handlePprof dispatches to net/http/pprof. Profiles that run for a while
// (profile, trace) honour ?seconds= and are bounded by the server's own
// request limits, not by the browser operation timeout.
func (s *Server) handlePprof(c *Ctx) error {
	name := strings.TrimPrefix(c.R.URL.Path, "/debug/pprof/")
	var h http.HandlerFunc
	switch name {
	case "":
		h = pprof.Index
	case "cmdline":
		h = pprof.Cmdline
	case "profile":
		h = pprof.Profile
	case "symbol":
		h = pprof.Symbol
	case "trace":
		h = pprof.Trace
	case "heap", "allocs", "goroutine", "block", "mutex", "threadcreate":
		h = pprof.Handler(name).ServeHTTP
	default:
		return Errorf(http.StatusNotFound, "not_found", "unknown profile %q; one of heap, allocs, goroutine, block, mutex, threadcreate, profile, trace, cmdline, symbol", name)
	}
	// The secure headers set no-store and nosniff already; pprof writes its
	// own content types.
	h(c.W, c.R)
	return nil
}
