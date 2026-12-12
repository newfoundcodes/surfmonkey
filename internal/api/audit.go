package api

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/audit"
	"github.com/newfoundcodes/surfmonkey/internal/openapi"
)

// The audit log records authenticated actions: every request that makes
// the browser work or changes state (and reads too with includeReads),
// plus administrative actions such as key management. Handlers add the
// URLs they touch with c.target(); action steps use targetFrom(ctx).

type auditSink struct {
	log  *audit.Logger
	cfg  struct{ includeReads bool }
	node string
}

// auditInfo collects per-request facts for the event.
type auditInfo struct {
	mu      sync.Mutex
	targets []string
	session string
	page    string
	job     string
	fields  map[string]any
}

type auditKey struct{}

func withAuditInfo(ctx context.Context, ai *auditInfo) context.Context {
	return context.WithValue(ctx, auditKey{}, ai)
}

func auditFrom(ctx context.Context) *auditInfo {
	ai, _ := ctx.Value(auditKey{}).(*auditInfo)
	return ai
}

func (ai *auditInfo) addTarget(u string) {
	if ai == nil || u == "" {
		return
	}
	ai.mu.Lock()
	defer ai.mu.Unlock()
	if len(ai.targets) >= 32 {
		return
	}
	for _, t := range ai.targets {
		if t == u {
			return
		}
	}
	ai.targets = append(ai.targets, u)
}

// addField records a fact about the request that goes into its event as a field.
func (ai *auditInfo) addField(name string, value any) {
	if ai == nil {
		return
	}
	ai.mu.Lock()
	defer ai.mu.Unlock()
	if ai.fields == nil {
		ai.fields = map[string]any{}
	}
	ai.fields[name] = value
}

// auditField adds a field to the audit event of the request.
func (c *Ctx) auditField(name string, value any) {
	if c == nil || c.aud == nil {
		return
	}
	c.aud.addField(name, value)
}

// target records a URL the request navigates to or fetches.
func (c *Ctx) target(u string) {
	if c == nil || c.aud == nil {
		return
	}
	c.aud.addTarget(u)
}

// targetFrom records a URL from code that only has a context.
func targetFrom(ctx context.Context, u string) {
	if ai := auditFrom(ctx); ai != nil {
		ai.addTarget(u)
	}
}

func (c *Ctx) auditIDs(session, page, job string) {
	if c == nil || c.aud == nil {
		return
	}
	c.aud.mu.Lock()
	if session != "" {
		c.aud.session = session
	}
	if page != "" {
		c.aud.page = page
	}
	if job != "" {
		c.aud.job = job
	}
	c.aud.mu.Unlock()
}

// actorOf converts the identity to the audit actor.
func actorOf(c *Ctx) audit.Actor {
	a := audit.Actor{Name: "anonymous", Kind: "anonymous"}
	if c.Ident != nil {
		a = audit.Actor{Name: c.Ident.Name, Kind: c.Ident.Kind, Scopes: c.Ident.Scopes, Admin: c.Ident.Admin, Token: c.Ident.Token != nil}
	}
	if c.Tenant != nil {
		a.Tenant = c.Tenant.Name
	}
	return a
}

// auditable tells whether an operation is logged by default.
func auditable(op openapi.Op, method string) bool {
	if op.NoAuth {
		return false
	}
	if op.Admin || op.Heavy || method != http.MethodGet {
		return true
	}
	switch op.ID {
	case "jobResult", "getDownload", "sessionDownload", "downloadFile", "pageDownload":
		return true
	}
	return false
}

// request writes the event for a finished request.
func (s *auditSink) request(c *Ctx, op openapi.Op, status int, bytesOut int64, took time.Duration, problem string) {
	if s == nil || s.log == nil {
		return
	}
	if !s.cfg.includeReads && !auditable(op, c.R.Method) {
		return
	}
	ev := audit.Event{Node: s.node, RequestID: c.RequestID, Actor: actorOf(c), Client: c.Server.clientIP(c.R), Action: op.ID, Method: c.R.Method, Path: c.R.URL.Path, Status: status, Error: problem, BytesOut: bytesOut, DurationMs: took.Milliseconds()}
	if c.R.ContentLength > 0 {
		ev.BytesIn = c.R.ContentLength
	}
	if ai := c.aud; ai != nil {
		ai.mu.Lock()
		ev.Targets = append([]string{}, ai.targets...)
		ev.Session, ev.Page, ev.Job = ai.session, ai.page, ai.job
		if len(ai.fields) > 0 {
			ev.Fields = map[string]any{}
			for k, v := range ai.fields {
				ev.Fields[k] = v
			}
		}
		ai.mu.Unlock()
	}
	if ev.Session == "" {
		ev.Session = c.R.PathValue("sessionId")
	}
	if ev.Page == "" {
		ev.Page = c.R.PathValue("pageId")
	}
	if ev.Job == "" {
		ev.Job = c.R.PathValue("jobId")
	}
	s.log.Write(ev)
}

// event writes an administrative or lifecycle event outside the request
// flow (key created, reload…).
func (s *auditSink) event(c *Ctx, action string, fields map[string]any) {
	if s == nil || s.log == nil {
		return
	}
	ev := audit.Event{Node: s.node, Action: action, Fields: fields}
	if c != nil {
		ev.RequestID, ev.Actor, ev.Client, ev.Method, ev.Path = c.RequestID, actorOf(c), c.Server.clientIP(c.R), c.R.Method, c.R.URL.Path
	}
	s.log.Write(ev)
}

// audit records an administrative action.
func (s *Server) audit(c *Ctx, action string, fields map[string]any) {
	s.auditLog.event(c, action, fields)
}
