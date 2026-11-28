package api

import (
	"net/http"
	"strconv"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/breaker"
	"github.com/newfoundcodes/surfmonkey/internal/openapi"
)

// BreakerResponse describes the circuit breaker and every tracked host.
type BreakerResponse struct {
	Enabled       bool                 `json:"enabled" doc:"limits.breaker.enabled."`
	Window        string               `json:"window,omitempty" doc:"Sliding window."`
	MinRequests   int                  `json:"minRequests,omitempty" doc:"Navigations before a host may trip."`
	FailureRatio  float64              `json:"failureRatio,omitempty" doc:"Share of failures that trips a host."`
	Cooldown      string               `json:"cooldown,omitempty" doc:"First open period."`
	MaxCooldown   string               `json:"maxCooldown,omitempty" doc:"Longest open period."`
	Open          int                  `json:"open" doc:"Hosts currently short-circuited."`
	Trips         int64                `json:"trips" doc:"Trips since start."`
	ShortCircuits int64                `json:"shortCircuits" doc:"Navigations refused since start."`
	Hosts         []breaker.HostStatus `json:"hosts" doc:"Tracked hosts, open ones first."`
}

// BreakerTripRequest opens a host by hand.
type BreakerTripRequest struct {
	Duration string `json:"duration,omitempty" doc:"How long to keep the host open, as a Go duration (default limits.breaker.cooldown)." example:"10m"`
}

// BreakerResetResult reports a reset.
type BreakerResetResult struct {
	Host  string `json:"host" doc:"Normalised host name."`
	Known bool   `json:"known" doc:"The host had a record."`
}

func (s *Server) breakerSummary() BreakerResponse {
	b := s.engine.Breaker()
	resp := BreakerResponse{Enabled: b != nil, Hosts: []breaker.HostStatus{}}
	if b == nil {
		return resp
	}
	cfg := b.Config()
	resp.Window, resp.MinRequests, resp.FailureRatio = cfg.Window.String(), cfg.MinRequests, cfg.FailureRatio
	resp.Cooldown, resp.MaxCooldown = cfg.Cooldown.String(), cfg.MaxCooldown.String()
	resp.Open = b.OpenCount()
	resp.Trips, resp.ShortCircuits = b.Counters()
	resp.Hosts = b.Hosts()
	return resp
}

func (s *Server) registerBreakerRoutes(r *Router) {
	tag := []string{"Admin"}
	disabled := func() error {
		return Errorf(http.StatusNotFound, "not_found", "the circuit breaker is disabled (limits.breaker.enabled)")
	}
	r.Handle("GET", "/api/v1/admin/breaker", func(c *Ctx) error {
		return c.OK(s.breakerSummary())
	}, openapi.Op{ID: "adminBreaker", Summary: "Circuit breaker state", Description: "Every host with recent failures, its state (closed, open, half-open), failure rate, trips and when it reopens.", Tags: tag, Admin: true, Responses: []openapi.Resp{{Status: 200, Description: "Breaker state.", Body: BreakerResponse{}}}})
	r.Handle("DELETE", "/api/v1/admin/breaker", func(c *Ctx) error {
		b := s.engine.Breaker()
		if b == nil {
			return disabled()
		}
		return c.OK(CountResult{Count: b.ResetAll()})
	}, openapi.Op{ID: "adminBreakerResetAll", Summary: "Close every circuit", Description: "Forgets the failure history of every host.", Tags: tag, Admin: true, Responses: []openapi.Resp{{Status: 404, Description: "The circuit breaker is disabled (limits.breaker.enabled).", Body: Problem{}}, {Status: 200, Description: "Hosts forgotten.", Body: CountResult{}}}})
	r.Handle("GET", "/api/v1/admin/breaker/{host}", func(c *Ctx) error {
		b := s.engine.Breaker()
		if b == nil {
			return disabled()
		}
		return c.OK(b.Status(c.Param("host")))
	}, openapi.Op{ID: "adminBreakerHost", NoLookup: true, Summary: "Circuit state of a host", Tags: tag, Admin: true, Responses: []openapi.Resp{{Status: 404, Description: "The circuit breaker is disabled (limits.breaker.enabled).", Body: Problem{}}, {Status: 200, Description: "Host state (closed with no counters when unknown).", Body: breaker.HostStatus{}}}})
	r.Handle("DELETE", "/api/v1/admin/breaker/{host}", func(c *Ctx) error {
		b := s.engine.Breaker()
		if b == nil {
			return disabled()
		}
		host := c.Param("host")
		return c.OK(BreakerResetResult{Host: b.Status(host).Host, Known: b.Reset(host)})
	}, openapi.Op{ID: "adminBreakerReset", NoLookup: true, Summary: "Close a host's circuit", Description: "Forgets the host's failures so navigations resume at once.", Tags: tag, Admin: true, Responses: []openapi.Resp{{Status: 404, Description: "The circuit breaker is disabled (limits.breaker.enabled).", Body: Problem{}}, {Status: 200, Description: "Reset.", Body: BreakerResetResult{}}}})
	r.Handle("POST", "/api/v1/admin/breaker/{host}/trip", func(c *Ctx) error {
		b := s.engine.Breaker()
		if b == nil {
			return disabled()
		}
		var req BreakerTripRequest
		if err := c.Bind(&req, true); err != nil {
			return err
		}
		var d time.Duration
		if req.Duration != "" {
			var err error
			if d, err = time.ParseDuration(req.Duration); err != nil || d <= 0 {
				return BadRequest("duration must be a positive Go duration such as 10m")
			}
		}
		st, err := b.Trip(c.Param("host"), d)
		if err != nil {
			return Errorf(http.StatusConflict, "conflict", "%v", err)
		}
		return c.OK(st)
	}, openapi.Op{ID: "adminBreakerTrip", NoLookup: true, Summary: "Open a host's circuit by hand", Description: "Refuses navigations to the host for the given duration, for example to spare a partner site during an incident.", Tags: tag, Admin: true, Request: BreakerTripRequest{}, RequestOptional: true, Responses: []openapi.Resp{{Status: 404, Description: "The circuit breaker is disabled (limits.breaker.enabled).", Body: Problem{}}, {Status: 200, Description: "Host state.", Body: breaker.HostStatus{}}, {Status: 409, Description: "The host is exempt.", Body: Problem{}}}})
}

// breakerRetryAfter sets Retry-After on host_circuit_open problems.
func breakerRetryAfter(h http.Header, p *Problem) {
	details, ok := p.Details.(map[string]any)
	if !ok {
		return
	}
	if ms, ok := details["retryAfterMs"].(int64); ok {
		secs := int(ms/1000) + 1
		h.Set("Retry-After", strconv.Itoa(secs))
	}
}
