package api

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/config"
	"github.com/newfoundcodes/surfmonkey/internal/openapi"
	"github.com/newfoundcodes/surfmonkey/internal/quota"
	"github.com/newfoundcodes/surfmonkey/internal/redisx"
)

// Quotas count browser operations — one-shot renders, session page work,
// job submissions, every operation of a batch — per subject in the UTC day
// and the calendar month. The subject is the tenant, else the API key, else
// the client address. Usage is reported with the IETF RateLimit headers on
// every counted response and refused with 429 quota_exceeded.

// newQuotaCounter builds the counter from the configuration: Redis when the
// rate limiter's Redis is configured (shared across replicas), memory
// otherwise.
func (s *Server) newQuotaCounter(cfg *config.Config) (quota.Counter, error) {
	if !cfg.Security.Quotas.Enabled {
		return nil, nil
	}
	local := quota.NewMemory(cfg.Security.RateLimit.MaxClients)
	rl := cfg.Security.RateLimit.Redis
	if !rl.Enabled {
		return local, nil
	}
	client, err := redisx.Connect(context.Background(), redisx.Options{Address: rl.Address, Username: rl.Username, Password: rl.Password, DB: rl.DB, TLS: rl.TLS, Timeout: rl.Timeout.Std()})
	if err != nil {
		return nil, fmt.Errorf("quota counter: %w", err)
	}
	s.closers = append(s.closers, client.Close)
	prefix := strings.TrimSuffix(rl.KeyPrefix, "ratelimit:")
	if prefix == "" || prefix == rl.KeyPrefix {
		prefix = "surfmonkey:"
	}
	opts := quota.RedisOptions{KeyPrefix: prefix + "quota:", Timeout: rl.Timeout.Std(), FailOpen: rl.FailOpen}
	if rl.FailOpen {
		opts.Fallback = local
	}
	return quota.NewRedis(client, opts), nil
}

// quotaSubject identifies whose quota a request consumes.
func (s *Server) quotaSubject(c *Ctx) string {
	switch {
	case c.Tenant != nil:
		return c.Tenant.Name
	case c.Key != "":
		return "key:" + c.Key
	default:
		return "ip:" + s.clientIP(c.R)
	}
}

// quotaLimitsFor resolves the limits of a request: tenant overrides (-1 =
// unlimited) over the global defaults.
func (s *Server) quotaLimitsFor(t *config.TenantConfig) quota.Limits {
	l := quota.Limits{Daily: s.cfg.Security.Quotas.Daily, Monthly: s.cfg.Security.Quotas.Monthly}
	if t == nil {
		return l
	}
	switch {
	case t.Limits.Daily < 0:
		l.Daily = 0
	case t.Limits.Daily > 0:
		l.Daily = t.Limits.Daily
	}
	switch {
	case t.Limits.Monthly < 0:
		l.Monthly = 0
	case t.Limits.Monthly > 0:
		l.Monthly = t.Limits.Monthly
	}
	return l
}

// countsAgainstQuota tells whether an operation consumes quota: browser
// work (one-shots and session page operations), job submissions and the
// automation endpoint. Batches account for their operations themselves.
func countsAgainstQuota(op openapi.Op) bool {
	switch op.ID {
	case "createJob", "automate", "createSession", "createPage":
		return true
	case "runBatch":
		return false
	}
	return op.Heavy
}

// takeQuota counts n operations for the request and writes the RateLimit
// headers. It returns the 429 problem when a window is exhausted.
func (s *Server) takeQuota(c *Ctx, n int64) error {
	if s.quotas == nil || c.Admin {
		return nil
	}
	limits := s.quotaLimitsFor(c.Tenant)
	if limits.Unlimited() {
		return nil
	}
	now := time.Now()
	st, ok, err := s.quotas.Take(c.R.Context(), s.quotaSubject(c), limits, n, now)
	if err != nil {
		s.quotaErrors.Add(1)
		s.log.Warn("quota counter unavailable; refusing the operation", "error", err)
		c.W.Header().Set("Retry-After", "1")
		return Errorf(http.StatusServiceUnavailable, "quota_unavailable", "the quota store is unreachable; retry shortly")
	}
	writeQuotaHeaders(c.W.Header(), st, now)
	if !ok {
		s.mQuotaExceeded.Inc(c.tenantLabel())
		w := st.Exceeded
		retry := int(time.Until(w.ResetAt).Seconds()) + 1
		c.W.Header().Set("Retry-After", strconv.Itoa(retry))
		return Errorf(http.StatusTooManyRequests, "quota_exceeded", "%s quota of %d operations exhausted; resets at %s", w.Name, w.Limit, w.ResetAt.Format(time.RFC3339)).
			WithDetails(QuotaProblem{Window: w.Name, Limit: w.Limit, Used: w.Used, ResetAt: w.ResetAt, RetryAfterSeconds: retry})
	}
	return nil
}

// QuotaProblem is the details object of a quota_exceeded problem.
type QuotaProblem struct {
	Window            string    `json:"window" doc:"daily or monthly."`
	Limit             int64     `json:"limit" doc:"Operations allowed in the window."`
	Used              int64     `json:"used" doc:"Operations already counted."`
	ResetAt           time.Time `json:"resetAt" doc:"When the window resets (UTC)."`
	RetryAfterSeconds int       `json:"retryAfterSeconds" doc:"Seconds until the reset."`
}

// writeQuotaHeaders emits draft-ietf-httpapi-ratelimit-headers fields:
// RateLimit-Policy lists every window, RateLimit the tightest one.
func writeQuotaHeaders(h http.Header, st quota.Status, now time.Time) {
	if len(st.Windows) == 0 {
		return
	}
	policies := make([]string, 0, len(st.Windows))
	for _, w := range st.Windows {
		policies = append(policies, fmt.Sprintf("%q;q=%d;w=%d", w.Name, w.Limit, w.Seconds))
	}
	h.Set("RateLimit-Policy", strings.Join(policies, ", "))
	if t := st.Tightest(); t != nil {
		reset := int(t.ResetAt.Sub(now).Seconds())
		if reset < 0 {
			reset = 0
		}
		h.Set("RateLimit", fmt.Sprintf("%q;r=%d;t=%d", t.Name, t.Remaining, reset))
	}
}

// QuotaStatusResponse reports usage for a subject.
type QuotaStatusResponse struct {
	Enabled bool            `json:"enabled" doc:"Quotas are configured."`
	Store   string          `json:"store,omitempty" doc:"Counter backend (memory, redis)."`
	Subject string          `json:"subject,omitempty" doc:"Whose usage this is."`
	Windows []*quota.Window `json:"windows,omitempty" doc:"Usage per limited window."`
}

// QuotaListResponse lists subjects with usage.
type QuotaListResponse struct {
	Enabled  bool                  `json:"enabled" doc:"Quotas are configured."`
	Store    string                `json:"store,omitempty" doc:"Counter backend."`
	Subjects []QuotaStatusResponse `json:"subjects" doc:"Usage per subject in the current month."`
	Count    int                   `json:"count" doc:"Number of subjects."`
}

func (s *Server) quotaStatusFor(ctx context.Context, subject string, t *config.TenantConfig, now time.Time) (QuotaStatusResponse, error) {
	resp := QuotaStatusResponse{Enabled: s.quotas != nil, Subject: subject}
	if s.quotas == nil {
		return resp, nil
	}
	resp.Store = s.quotas.Name()
	limits := s.quotaLimitsFor(t)
	if limits.Unlimited() {
		return resp, nil
	}
	st, err := s.quotas.Peek(ctx, subject, limits, now)
	if err != nil {
		return resp, err
	}
	resp.Windows = st.Windows
	return resp, nil
}

func (s *Server) registerQuotaRoutes(r *Router) {
	r.Handle("GET", "/api/v1/quota", func(c *Ctx) error {
		resp, err := s.quotaStatusFor(c.R.Context(), s.quotaSubject(c), c.Tenant, time.Now())
		if err != nil {
			return Errorf(http.StatusServiceUnavailable, "quota_unavailable", "%v", err)
		}
		return c.OK(resp)
	}, openapi.Op{ID: "quota", Summary: "Current quota usage", Description: "The caller's usage in the daily and monthly windows (empty when quotas are disabled or the caller is unlimited). The same numbers travel as RateLimit and RateLimit-Policy headers on every counted response.", Tags: []string{"System"}, Responses: []openapi.Resp{{Status: 200, Description: "Usage.", Body: QuotaStatusResponse{}}}})
	if s.cfg.Security.DisableAdminAPI {
		return
	}
	tag := []string{"Admin"}
	r.Handle("GET", "/api/v1/admin/quotas", func(c *Ctx) error {
		out := QuotaListResponse{Enabled: s.quotas != nil, Subjects: []QuotaStatusResponse{}}
		if s.quotas == nil {
			return c.OK(out)
		}
		now := time.Now()
		out.Store = s.quotas.Name()
		subjects, err := s.quotas.Subjects(c.R.Context(), now)
		if err != nil {
			return Errorf(http.StatusServiceUnavailable, "quota_unavailable", "%v", err)
		}
		for _, sub := range subjects {
			st, err := s.quotaStatusFor(c.R.Context(), sub, s.cfg.TenantByName(sub), now)
			if err != nil {
				continue
			}
			out.Subjects = append(out.Subjects, st)
		}
		out.Count = len(out.Subjects)
		return c.OK(out)
	}, openapi.Op{ID: "adminQuotas", Summary: "List quota usage", Description: "Every subject (tenant, key:…, ip:…) with usage in the current month.", Tags: tag, Admin: true, Responses: []openapi.Resp{{Status: 200, Description: "Usage per subject.", Body: QuotaListResponse{}}}})
	r.Handle("GET", "/api/v1/admin/quotas/{subject}", func(c *Ctx) error {
		sub := c.Param("subject")
		resp, err := s.quotaStatusFor(c.R.Context(), sub, s.cfg.TenantByName(sub), time.Now())
		if err != nil {
			return Errorf(http.StatusServiceUnavailable, "quota_unavailable", "%v", err)
		}
		return c.OK(resp)
	}, openapi.Op{ID: "adminQuota", Summary: "Quota usage of a subject", Tags: tag, Admin: true, Responses: []openapi.Resp{{Status: 200, Description: "Usage.", Body: QuotaStatusResponse{}}}})
	r.Handle("DELETE", "/api/v1/admin/quotas/{subject}", func(c *Ctx) error {
		if s.quotas == nil {
			return c.OK(OKResult{OK: true})
		}
		if err := s.quotas.Reset(c.R.Context(), c.Param("subject"), time.Now()); err != nil {
			return Errorf(http.StatusServiceUnavailable, "quota_unavailable", "%v", err)
		}
		return c.OK(OKResult{OK: true})
	}, openapi.Op{ID: "adminResetQuota", Summary: "Reset a subject's quota", Description: "Clears the daily and monthly counters of a tenant, key or address, for example after a plan upgrade.", Tags: tag, Admin: true, Responses: []openapi.Resp{{Status: 200, Description: "Reset.", Body: OKResult{}}}})
}
