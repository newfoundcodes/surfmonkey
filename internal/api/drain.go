package api

import (
	"context"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/openapi"
)

// drainState is the server's "stop taking new work" switch. While draining,
// the readiness probe fails so load balancers route elsewhere, new sessions
// and job submissions are refused with 503 and a Retry-After, and existing
// sessions keep working so clients can finish what they started. After the
// grace period the drain can close the remaining sessions and ask the
// process to shut down; a drain without shutdown stays in place until it is
// cancelled, which is how an instance is parked for maintenance.
type drainState struct {
	mu            sync.Mutex
	active        bool
	since         time.Time
	until         time.Time
	reason        string
	closeSessions bool
	shutdown      bool
	source        string
	timer         *time.Timer
	done          bool
	completedAt   time.Time
}

// DrainRequest starts a drain.
type DrainRequest struct {
	GracePeriod   string `json:"gracePeriod,omitempty" doc:"How long existing sessions may keep working before the drain completes, as a Go duration (default server.drainGracePeriod, e.g. 30s, 5m)."`
	Reason        string `json:"reason,omitempty" doc:"Free text shown in the readiness response and the status."`
	CloseSessions bool   `json:"closeSessions,omitempty" doc:"Close every remaining session when the grace period ends."`
	Shutdown      bool   `json:"shutdown,omitempty" doc:"Stop the process gracefully when the grace period ends (in-flight requests get server.shutdownTimeout)."`
}

// DrainStatus describes the drain.
type DrainStatus struct {
	Draining         bool       `json:"draining" doc:"A drain is in progress."`
	Since            *time.Time `json:"since,omitempty" doc:"When the drain started."`
	Until            *time.Time `json:"until,omitempty" doc:"When the grace period ends."`
	RemainingSeconds float64    `json:"remainingSeconds,omitempty" doc:"Seconds left in the grace period."`
	Reason           string     `json:"reason,omitempty" doc:"Reason given when the drain started."`
	Source           string     `json:"source,omitempty" doc:"What started the drain: admin, signal."`
	CloseSessions    bool       `json:"closeSessions,omitempty" doc:"Sessions are closed when the grace period ends."`
	Shutdown         bool       `json:"shutdown,omitempty" doc:"The process stops when the grace period ends."`
	Completed        bool       `json:"completed,omitempty" doc:"The grace period has ended; the end-of-drain actions ran."`
	Sessions         int        `json:"sessions" doc:"Sessions still open."`
	InFlight         int        `json:"inFlight" doc:"Browser operations currently running."`
	Waiting          int        `json:"waiting" doc:"Requests waiting for a browser slot."`
	QueuedJobs       int        `json:"queuedJobs,omitempty" doc:"Jobs still queued (they resume on the next start with sqlite persistence)."`
	RunningJobs      int        `json:"runningJobs,omitempty" doc:"Jobs currently running."`
}

// Draining reports whether the server refuses new work.
func (s *Server) Draining() bool {
	s.drain.mu.Lock()
	defer s.drain.mu.Unlock()
	return s.drain.active
}

// drainRetryAfter is the Retry-After hint on refusals during a drain.
const drainRetryAfter = 15

// StartDrain begins (or re-parameterises) a drain. source names the caller
// for the status; grace bounds how long sessions may keep working.
func (s *Server) StartDrain(grace time.Duration, reason, source string, closeSessions, shutdown bool) DrainStatus {
	if grace < 0 {
		grace = 0
	}
	now := time.Now()
	s.drain.mu.Lock()
	if s.drain.timer != nil {
		s.drain.timer.Stop()
	}
	if !s.drain.active {
		s.drain.since = now
	}
	s.drain.active = true
	s.drain.done = false
	s.drain.until = now.Add(grace)
	s.drain.reason = reason
	s.drain.source = source
	s.drain.closeSessions = closeSessions
	s.drain.shutdown = shutdown
	s.drain.timer = time.AfterFunc(grace, s.completeDrain)
	s.drain.mu.Unlock()
	s.log.Warn("draining: readiness is off and new sessions are refused", "grace", grace.String(), "reason", reason, "source", source, "closeSessions", closeSessions, "shutdown", shutdown)
	return s.drainStatus()
}

// completeDrain runs when the grace period ends.
func (s *Server) completeDrain() {
	s.drain.mu.Lock()
	if !s.drain.active || s.drain.done {
		s.drain.mu.Unlock()
		return
	}
	s.drain.done = true
	s.drain.completedAt = time.Now()
	closeSessions, shutdown := s.drain.closeSessions, s.drain.shutdown
	s.drain.mu.Unlock()
	if closeSessions {
		n := s.engine.Sessions.CloseAll("drain")
		s.log.Info("drain closed the remaining sessions", "closed", n)
	}
	if shutdown {
		s.log.Info("drain grace period over; shutting down")
		s.requestShutdown()
	}
}

// CancelDrain ends a drain that has not requested a shutdown.
func (s *Server) CancelDrain() (DrainStatus, bool) {
	s.drain.mu.Lock()
	if !s.drain.active {
		s.drain.mu.Unlock()
		return s.drainStatus(), false
	}
	if s.drain.done && s.drain.shutdown {
		s.drain.mu.Unlock()
		return s.drainStatus(), false
	}
	if s.drain.timer != nil {
		s.drain.timer.Stop()
	}
	s.drain.active, s.drain.done = false, false
	s.drain.since, s.drain.until, s.drain.completedAt = time.Time{}, time.Time{}, time.Time{}
	s.drain.reason, s.drain.source = "", ""
	s.drain.closeSessions, s.drain.shutdown = false, false
	s.drain.timer = nil
	s.drain.mu.Unlock()
	s.log.Info("drain cancelled; accepting new work again")
	return s.drainStatus(), true
}

// drainStatus snapshots the drain for responses.
func (s *Server) drainStatus() DrainStatus {
	s.drain.mu.Lock()
	st := DrainStatus{Draining: s.drain.active, Reason: s.drain.reason, Source: s.drain.source, CloseSessions: s.drain.closeSessions, Shutdown: s.drain.shutdown, Completed: s.drain.done}
	if s.drain.active {
		since, until := s.drain.since, s.drain.until
		st.Since, st.Until = &since, &until
		if rem := time.Until(until); rem > 0 {
			st.RemainingSeconds = rem.Seconds()
		}
	}
	s.drain.mu.Unlock()
	st.Sessions = s.engine.Sessions.Count()
	st.InFlight = s.slots.InUse()
	st.Waiting = s.slots.Waiting()
	if s.jobs != nil {
		js := s.jobs.Stats()
		st.QueuedJobs, st.RunningJobs = js.Queued, js.Running
	}
	return st
}

// refuseIfDraining returns the 503 problem used for new work during a drain.
func (s *Server) refuseIfDraining(c *Ctx, what string) error {
	if !s.Draining() {
		return nil
	}
	s.drain.mu.Lock()
	reason := s.drain.reason
	s.drain.mu.Unlock()
	c.W.Header().Set("Retry-After", strconv.Itoa(drainRetryAfter))
	msg := "the server is draining and accepts no new " + what
	if reason != "" {
		msg += " (" + reason + ")"
	}
	return Errorf(http.StatusServiceUnavailable, "draining", "%s", msg)
}

// ShutdownRequests delivers one value when a drain asks the process to
// stop. The serve command selects on it next to the signal context.
func (s *Server) ShutdownRequests() <-chan struct{} { return s.shutdownReq }

func (s *Server) requestShutdown() {
	s.shutdownOnce.Do(func() { close(s.shutdownReq) })
}

// WaitForHandoff blocks until no session is open, the hand-off period has
// passed, or ctx ends. It is the "session hand-off" step of a signal driven
// shutdown: readiness is already off, so no new sessions arrive, and the
// ones still open get up to handoff to finish.
func (s *Server) WaitForHandoff(ctx context.Context, handoff time.Duration) int {
	if handoff <= 0 {
		return s.engine.Sessions.Count()
	}
	deadline := time.NewTimer(handoff)
	defer deadline.Stop()
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for {
		if s.engine.Sessions.Count() == 0 {
			return 0
		}
		select {
		case <-ctx.Done():
			return s.engine.Sessions.Count()
		case <-deadline.C:
			return s.engine.Sessions.Count()
		case <-tick.C:
		}
	}
}

func (s *Server) registerDrainRoutes(r *Router) {
	tag := []string{"Admin"}
	r.Handle("GET", "/api/v1/admin/drain", func(c *Ctx) error { return c.OK(s.drainStatus()) }, openapi.Op{ID: "adminDrainStatus", Summary: "Drain status", Description: "Whether the instance is draining, how long the grace period has left and how much work is still in flight.", Tags: tag, Admin: true, Responses: []openapi.Resp{{Status: 200, Description: "Status.", Body: DrainStatus{}}}})
	r.Handle("POST", "/api/v1/admin/drain", s.handleAdminDrain, openapi.Op{ID: "adminDrain", Summary: "Start draining", Description: "Flips the readiness probe to 503 immediately so load balancers stop routing here, refuses new sessions and job submissions with 503 draining, and lets existing sessions and one-shot requests finish during the grace period. Optionally closes the remaining sessions and shuts the process down when the grace period ends. Calling it again changes the parameters of the running drain.", Tags: tag, Admin: true, Request: DrainRequest{}, RequestOptional: true, Responses: []openapi.Resp{{Status: 200, Description: "Drain started.", Body: DrainStatus{}}}})
	r.Handle("DELETE", "/api/v1/admin/drain", s.handleAdminUndrain, openapi.Op{ID: "adminUndrain", Summary: "Cancel a drain", Description: "Turns readiness back on and accepts new work again. A drain whose grace period ended with shutdown requested cannot be cancelled.", Tags: tag, Admin: true, Responses: []openapi.Resp{{Status: 200, Description: "Status after the cancel.", Body: DrainStatus{}}, {Status: 409, Description: "The process is already shutting down.", Body: Problem{}}}})
}

func (s *Server) handleAdminDrain(c *Ctx) error {
	var req DrainRequest
	if err := c.Bind(&req, true); err != nil {
		return err
	}
	grace := s.cfg.Server.DrainGracePeriod.Std()
	if req.GracePeriod != "" {
		d, err := time.ParseDuration(req.GracePeriod)
		if err != nil || d < 0 {
			return BadRequest("gracePeriod must be a non-negative duration such as 30s or 5m")
		}
		grace = d
	}
	return c.OK(s.StartDrain(grace, req.Reason, "admin", req.CloseSessions, req.Shutdown))
}

func (s *Server) handleAdminUndrain(c *Ctx) error {
	st, ok := s.CancelDrain()
	if !ok {
		if st.Draining {
			return Errorf(http.StatusConflict, "conflict", "the drain already requested a shutdown and cannot be cancelled")
		}
	}
	return c.OK(st)
}
