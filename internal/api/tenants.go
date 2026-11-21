package api

import (
	"net/http"
	"strconv"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/browser"
	"github.com/newfoundcodes/surfmonkey/internal/config"
	"github.com/newfoundcodes/surfmonkey/internal/jobs"
	"github.com/newfoundcodes/surfmonkey/internal/openapi"
	"github.com/newfoundcodes/surfmonkey/internal/ratelimit"
	"github.com/newfoundcodes/surfmonkey/internal/urlpolicy"
)

// Tenants are named API keys with their own defaults, host restrictions and
// limits (security.tenants). Everything a tenant creates — sessions, pages,
// jobs, downloads — is owned by it: other tenants cannot see or touch it,
// admins see everything. Plain security.apiKeys keep the historical
// behaviour (no owner, shared visibility).

// setupTenants prepares per-tenant rate limiters and slot caps.
func (s *Server) setupTenants() {
	s.tenantLimiters = map[string]ratelimit.Allower{}
	for _, t := range s.cfg.Security.Tenants {
		if t.Limits.RequestsPerSecond > 0 {
			burst := t.Limits.Burst
			if burst <= 0 {
				burst = int(t.Limits.RequestsPerSecond)
				if burst < 1 {
					burst = 1
				}
			}
			s.tenantLimiters[t.Name] = ratelimit.New(t.Limits.RequestsPerSecond, burst, 16)
		}
		if t.Limits.MaxConcurrent > 0 {
			s.slots.SetCap(tenantClient(t.Name), t.Limits.MaxConcurrent)
		}
	}
}

// tenantClient is the fair-queue identity shared by all keys of a tenant.
func tenantClient(name string) string { return "tenant:" + name }

// owner returns the tenant name that owns what the request creates.
func (c *Ctx) owner() string {
	if c.Tenant == nil {
		return ""
	}
	return c.Tenant.Name
}

// tenantLimit applies the tenant's own token bucket after the global one.
func (s *Server) tenantLimit(c *Ctx) error {
	if c.Tenant == nil {
		return nil
	}
	lim := s.tenantLimiters[c.Tenant.Name]
	if lim == nil {
		return nil
	}
	if ok, wait := lim.Allow("tenant"); !ok {
		s.mRateLimited.Inc()
		secs := int(wait.Seconds()) + 1
		c.W.Header().Set("Retry-After", strconv.Itoa(secs))
		return Errorf(http.StatusTooManyRequests, "rate_limited", "rate limit of tenant %s exceeded; retry in %d second(s)", c.Tenant.Name, secs)
	}
	return nil
}

// checkTenantURL enforces the tenant's allowed hosts on a URL the request
// names directly (navigation targets, base URLs, page and session URLs).
// Redirects and frames are covered by the session-level filter.
func (s *Server) checkTenantURL(c *Ctx, raw string) error {
	if c.Tenant == nil || raw == "" {
		return nil
	}
	if err := urlpolicy.CheckHosts(raw, c.Tenant.AllowedHosts); err != nil {
		return Errorf(http.StatusForbidden, browser.CodeURLDenied, "%v", err)
	}
	return nil
}

// tenantSessionOptions stamps a new session with its owner and the tenant's
// restrictions and defaults.
func (s *Server) tenantSessionOptions(c *Ctx, opts *browser.SessionOptions) error {
	t := c.Tenant
	if t == nil {
		return nil
	}
	opts.Owner = t.Name
	opts.AllowedHosts = append([]string(nil), t.AllowedHosts...)
	opts.MaxPages = t.Limits.MaxPagesPerSession
	if t.Limits.MaxSessions > 0 && s.engine.Sessions.CountOwned(t.Name) >= t.Limits.MaxSessions {
		return Errorf(http.StatusTooManyRequests, browser.CodeLimitExceeded, "tenant %s already has %d open sessions (limit %d)", t.Name, s.engine.Sessions.CountOwned(t.Name), t.Limits.MaxSessions)
	}
	if hasEmulationDefaults(t.Defaults) {
		if opts.Emulation == nil {
			opts.Emulation = &browser.EmulationOptions{}
		}
		applyEmulationDefaults(t.Defaults, opts.Emulation)
	}
	return nil
}

// applyTenantDefaults fills the request fields a tenant has defaults for.
func (s *Server) applyTenantDefaults(c *Ctx, req *RenderRequest) {
	t := c.Tenant
	if t == nil {
		return
	}
	d := t.Defaults
	if req.Timeout == 0 && d.Timeout > 0 {
		req.Timeout = browser.Millis(d.Timeout.Std().Milliseconds())
	}
	if req.WaitUntil == "" && d.WaitUntil != "" {
		req.WaitUntil = d.WaitUntil
	}
	// Session pages inherit the session's emulation; only fresh contexts
	// need the tenant defaults applied here.
	if req.SessionID == "" {
		applyEmulationDefaults(d, &req.EmulationOptions)
	}
}

func hasEmulationDefaults(d config.TenantDefaults) bool {
	return d.ViewportWidth > 0 || d.ViewportHeight > 0 || d.DeviceScaleFactor > 0 || d.UserAgent != "" || d.Locale != "" || d.Timezone != ""
}

func applyEmulationDefaults(d config.TenantDefaults, emu *browser.EmulationOptions) {
	if emu.Device == "" && emu.Viewport == nil && (d.ViewportWidth > 0 || d.ViewportHeight > 0 || d.DeviceScaleFactor > 0) {
		emu.Viewport = &browser.Viewport{Width: d.ViewportWidth, Height: d.ViewportHeight, DeviceScaleFactor: d.DeviceScaleFactor}
	}
	if emu.UserAgent == "" && d.UserAgent != "" {
		emu.UserAgent = d.UserAgent
	}
	if emu.Locale == "" && d.Locale != "" {
		emu.Locale = d.Locale
	}
	if emu.Timezone == "" && d.Timezone != "" {
		emu.Timezone = d.Timezone
	}
}

// visibleSession reports whether the request may see sess: admins and
// plain keys see everything, tenants only their own sessions.
func (c *Ctx) visibleSession(sess *browser.Session) bool {
	if c.Admin || c.Tenant == nil {
		return true
	}
	return sess.Owner == c.Tenant.Name
}

// visibleJob is the job counterpart of visibleSession.
func (c *Ctx) visibleJob(job *jobs.Job) bool {
	if c.Admin || c.Tenant == nil {
		return true
	}
	return job.Owner == c.Tenant.Name
}

// scopedSession resolves the request's session and hides other tenants'.
func (c *Ctx) scopedSession() (*browser.Session, error) {
	sess, err := c.Server.engine.Sessions.Get(c.Param("sessionId"))
	if err != nil {
		return nil, err
	}
	if !c.visibleSession(sess) {
		return nil, browser.NewError(browser.CodeNotFound, "session %q not found", c.Param("sessionId"))
	}
	return sess, nil
}

// TenantSummary is the admin view of a tenant.
type TenantSummary struct {
	Name         string                `json:"name" doc:"Tenant name."`
	Keys         int                   `json:"keys" doc:"Number of keys configured."`
	Admin        bool                  `json:"admin" doc:"Keys may call admin endpoints."`
	AllowedHosts []string              `json:"allowedHosts,omitempty" doc:"Host globs the tenant may navigate to."`
	Defaults     config.TenantDefaults `json:"defaults" doc:"Request defaults."`
	Limits       config.TenantLimits   `json:"limits" doc:"Configured caps."`
	Metadata     map[string]string     `json:"metadata,omitempty" doc:"Labels."`
	Sessions     int                   `json:"sessions" doc:"Open sessions owned by the tenant."`
	SlotsHeld    int                   `json:"slotsHeld" doc:"Browser slots currently held."`
	Quota        *QuotaStatusResponse  `json:"quota,omitempty" doc:"Quota usage when quotas are enabled."`
}

// TenantsResponse lists tenants.
type TenantsResponse struct {
	Tenants []TenantSummary `json:"tenants" doc:"Configured tenants."`
	Count   int             `json:"count" doc:"Number of tenants."`
}

func (s *Server) registerTenantRoutes(r *Router) {
	tag := []string{"Admin"}
	r.Handle("GET", "/api/v1/admin/tenants", func(c *Ctx) error {
		out := TenantsResponse{Tenants: []TenantSummary{}}
		for _, t := range s.cfg.Security.Tenants {
			sum := TenantSummary{Name: t.Name, Keys: len(t.Keys), Admin: t.Admin, AllowedHosts: t.AllowedHosts, Defaults: t.Defaults, Limits: t.Limits, Metadata: t.Metadata, Sessions: s.engine.Sessions.CountOwned(t.Name), SlotsHeld: s.slots.Held(tenantClient(t.Name))}
			if s.quotas != nil {
				tenant := t
				if q, err := s.quotaStatusFor(c.R.Context(), t.Name, &tenant, time.Now()); err == nil && len(q.Windows) > 0 {
					sum.Quota = &q
				}
			}
			out.Tenants = append(out.Tenants, sum)
		}
		out.Count = len(out.Tenants)
		return c.OK(out)
	}, openapi.Op{ID: "adminTenants", Summary: "List tenants", Description: "Every tenant of security.tenants with its defaults, limits and current usage (sessions, browser slots, quotas). Keys are never returned.", Tags: tag, Admin: true, Responses: []openapi.Resp{{Status: 200, Description: "Tenants.", Body: TenantsResponse{}}}})
}

// tenantLabel is the value used for the tenant metric label and logs.
func (c *Ctx) tenantLabel() string {
	if c.Tenant != nil {
		return c.Tenant.Name
	}
	if c.Key != "" {
		return "key"
	}
	return "anonymous"
}
