package browser

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"path"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/cdproto/network"
)

// requestOverride rewrites the next main document request.
type requestOverride struct {
	url     string
	method  string
	body    []byte
	headers map[string]string
	used    bool
}

// htmlFulfill answers the next main document request with static HTML.
type htmlFulfill struct {
	url  string
	html string
	used bool
}

type compiledRule struct {
	*InterceptRule
	re *regexp.Regexp
}

// interceptState tracks Fetch domain interception.
type interceptState struct {
	mu       sync.Mutex
	enabled  bool
	rules    []*compiledRule
	override *requestOverride
	fulfill  *htmlFulfill
	auth     *Credentials
	// proxyAuth answers proxy authentication challenges (session level).
	proxyAuth *Credentials
	policy    bool
	// egressOn enables the redirect, size and credential controls.
	egressOn bool
	// response adds the response stage to the patterns (size limit).
	response bool
	egress   egressState
	ruleSeq  int
}

// needsEnable reports whether the Fetch domain must be active.
func (s *interceptState) needsEnable() bool {
	return len(s.rules) > 0 || s.override != nil || s.fulfill != nil || s.auth != nil || s.proxyAuth != nil || s.policy || s.egressOn
}

// syncIntercept enables or disables Fetch interception according to the state.
// Callers must not hold s.mu.
func (p *Page) syncIntercept(ctx context.Context) error {
	p.intercept.mu.Lock()
	want := p.intercept.needsEnable()
	have := p.intercept.enabled
	auth := p.intercept.auth != nil || p.intercept.proxyAuth != nil
	response := p.intercept.response
	p.intercept.mu.Unlock()
	if want == have && !want {
		return nil
	}
	if !want {
		if _, err := call(ctx, p, fetch.Disable, cdp.Empty{}); err != nil {
			return WrapError(CodeProtocol, err, "disable interception")
		}
		p.intercept.mu.Lock()
		p.intercept.enabled = false
		p.intercept.mu.Unlock()
		return nil
	}
	params := fetch.EnableParams{
		Patterns:           []*fetch.RequestPattern{{URLPattern: "*", RequestStage: fetch.RequestStageRequest}},
		HandleAuthRequests: ptr(auth),
	}
	if response {
		params.Patterns = append(params.Patterns, &fetch.RequestPattern{URLPattern: "*", RequestStage: fetch.RequestStageResponse})
	}
	if _, err := call(ctx, p, fetch.Enable, params); err != nil {
		return WrapError(CodeProtocol, err, "enable interception")
	}
	p.intercept.mu.Lock()
	p.intercept.enabled = true
	p.intercept.mu.Unlock()
	return nil
}

// setRequestOverride arms a one-shot override for the next document request.
func (p *Page) setRequestOverride(o *requestOverride) {
	p.intercept.mu.Lock()
	p.intercept.override = o
	p.intercept.mu.Unlock()
}

func (p *Page) setHTMLFulfill(f *htmlFulfill) {
	p.intercept.mu.Lock()
	p.intercept.fulfill = f
	p.intercept.mu.Unlock()
}

// clearNavigationOverrides drops one-shot overrides after a navigation.
func (p *Page) clearNavigationOverrides(ctx context.Context) {
	p.intercept.mu.Lock()
	p.intercept.override = nil
	p.intercept.fulfill = nil
	p.intercept.mu.Unlock()
	_ = p.syncIntercept(ctx)
}

// SetCredentials configures HTTP authentication.
func (p *Page) SetCredentials(ctx context.Context, c *Credentials) error {
	p.intercept.mu.Lock()
	p.intercept.auth = c
	p.intercept.mu.Unlock()
	// Re-enable so handleAuthRequests reflects the new state.
	p.intercept.mu.Lock()
	p.intercept.enabled = false
	p.intercept.mu.Unlock()
	return p.syncIntercept(ctx)
}

// AddInterceptRules appends rules and returns them with ids assigned.
func (p *Page) AddInterceptRules(ctx context.Context, rules []InterceptRule) ([]InterceptRule, error) {
	max := p.engine.limits.MaxInterceptRules
	p.intercept.mu.Lock()
	if max > 0 && len(p.intercept.rules)+len(rules) > max {
		p.intercept.mu.Unlock()
		return nil, NewError(CodeLimitExceeded, "at most %d interception rules per page", max)
	}
	out := make([]InterceptRule, 0, len(rules))
	for i := range rules {
		r := rules[i]
		if err := validateRule(&r); err != nil {
			p.intercept.mu.Unlock()
			return nil, err
		}
		if r.ID == "" {
			p.intercept.ruleSeq++
			r.ID = fmt.Sprintf("rule_%d", p.intercept.ruleSeq)
		}
		cr := &compiledRule{InterceptRule: &r}
		if r.URLRegex != "" {
			re, err := regexp.Compile(r.URLRegex)
			if err != nil {
				p.intercept.mu.Unlock()
				return nil, NewError(CodeInvalidArgument, "invalid urlRegex %q: %v", r.URLRegex, err)
			}
			cr.re = re
		}
		p.intercept.rules = append(p.intercept.rules, cr)
		out = append(out, r)
	}
	p.intercept.mu.Unlock()
	if err := p.syncIntercept(ctx); err != nil {
		return nil, err
	}
	return out, nil
}

func validateRule(r *InterceptRule) error {
	switch r.Action {
	case "block", "fulfill", "modify", "continue", "delay":
	case "":
		r.Action = "block"
	default:
		return NewError(CodeInvalidArgument, "unknown interception action %q", r.Action)
	}
	if r.Action == "fulfill" && r.Status == 0 {
		r.Status = http.StatusOK
	}
	if r.Action == "delay" && r.DelayMs <= 0 {
		return NewError(CodeInvalidArgument, "delay action requires delayMs")
	}
	if r.DelayMs > 60000 {
		return NewError(CodeInvalidArgument, "delayMs must not exceed 60000")
	}
	if r.ErrorReason != "" && !validErrorReason(r.ErrorReason) {
		return NewError(CodeInvalidArgument, "unknown errorReason %q", r.ErrorReason)
	}
	for i, t := range r.ResourceTypes {
		r.ResourceTypes[i] = canonicalResourceType(t)
	}
	for i, m := range r.Methods {
		r.Methods[i] = strings.ToUpper(m)
	}
	return nil
}

// InterceptRules lists the active rules.
func (p *Page) InterceptRules() []InterceptRule {
	p.intercept.mu.Lock()
	defer p.intercept.mu.Unlock()
	out := make([]InterceptRule, 0, len(p.intercept.rules))
	for _, r := range p.intercept.rules {
		out = append(out, *r.InterceptRule)
	}
	return out
}

// RemoveInterceptRule deletes one rule.
func (p *Page) RemoveInterceptRule(ctx context.Context, id string) error {
	p.intercept.mu.Lock()
	idx := -1
	for i, r := range p.intercept.rules {
		if r.ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		p.intercept.mu.Unlock()
		return NewError(CodeNotFound, "interception rule %q not found", id)
	}
	p.intercept.rules = append(p.intercept.rules[:idx], p.intercept.rules[idx+1:]...)
	p.intercept.mu.Unlock()
	return p.syncIntercept(ctx)
}

// ClearInterceptRules deletes every rule.
func (p *Page) ClearInterceptRules(ctx context.Context) (int, error) {
	p.intercept.mu.Lock()
	n := len(p.intercept.rules)
	p.intercept.rules = nil
	p.intercept.mu.Unlock()
	return n, p.syncIntercept(ctx)
}

// handlePaused answers one intercepted request. It runs on its own goroutine.
func (p *Page) handlePaused(e *fetch.EventRequestPaused) {
	ctx, cancel := context.WithTimeout(p.ctx, 30*time.Second)
	defer cancel()
	if e.Request == nil {
		_, _ = call(ctx, p, fetch.ContinueRequest, fetch.ContinueRequestParams{RequestID: e.RequestID})
		return
	}
	if e.ResponseStatusCode != 0 || e.ResponseErrorReason != "" {
		p.handlePausedResponse(ctx, e)
		return
	}
	isMainDoc := e.ResourceType == network.ResourceTypeDocument && e.FrameID == p.frameID

	// One-shot HTML fulfilment for the main document. The request is answered
	// locally and never reaches the network, so it is served before the URL
	// policy runs; the base URL itself was validated when the navigation started.
	if isMainDoc {
		p.intercept.mu.Lock()
		f := p.intercept.fulfill
		if f != nil && !f.used && sameURL(f.url, e.Request.URL) {
			f.used = true
			p.intercept.mu.Unlock()
			p.markIntercepted(e.NetworkID, "html")
			_, err := call(ctx, p, fetch.FulfillRequest, fetch.FulfillRequestParams{
				RequestID:       e.RequestID,
				ResponseCode:    200,
				ResponseHeaders: []*fetch.HeaderEntry{{Name: "Content-Type", Value: "text/html; charset=utf-8"}, {Name: "Cache-Control", Value: "no-store"}},
				Body:            []byte(f.html),
			})
			if err != nil {
				p.engine.log.Debug("html fulfil failed", "error", err)
			}
			return
		}
		p.intercept.mu.Unlock()
	}

	// URL policy on documents (covers redirects and frames).
	p.intercept.mu.Lock()
	policy := p.intercept.policy
	egressOn := p.intercept.egressOn
	p.intercept.mu.Unlock()
	if policy && e.ResourceType == network.ResourceTypeDocument {
		if err := p.session.CheckURL(ctx, e.Request.URL); err != nil {
			p.engine.log.Warn("navigation blocked by url policy", "page", p.ID, "url", e.Request.URL, "error", err)
			p.engine.Stats.URLDenied.Add(1)
			p.markIntercepted(e.NetworkID, "policy")
			if isMainDoc {
				var ee *Error
				if errors.As(err, &ee) {
					p.noteViolation(ee.Code, ee.Message, map[string]any{"url": e.Request.URL})
				}
			}
			_, _ = call(ctx, p, fetch.FailRequest, fetch.FailRequestParams{RequestID: e.RequestID, ErrorReason: network.ErrorReasonBlockedByClient})
			return
		}
	}

	// Redirect limit on documents.
	var stripped []*fetch.HeaderEntry
	if egressOn {
		if max := p.engine.limits.MaxRedirects; max > 0 && e.ResourceType == network.ResourceTypeDocument {
			if hops := p.countRedirect(e.NetworkID); hops > max {
				p.engine.log.Warn("navigation stopped: too many redirects", "page", p.ID, "url", e.Request.URL, "redirects", hops, "limit", max)
				p.engine.Stats.RedirectsCut.Add(1)
				p.markIntercepted(e.NetworkID, "redirects")
				if isMainDoc {
					p.noteViolation(CodeTooManyRedirects, fmt.Sprintf("the navigation followed more than %d redirects (limits.maxRedirects); the last one led to %s", max, e.Request.URL), map[string]any{"url": e.Request.URL, "redirects": hops, "limit": max})
				}
				_, _ = call(ctx, p, fetch.FailRequest, fetch.FailRequestParams{RequestID: e.RequestID, ErrorReason: network.ErrorReasonBlockedByClient})
				return
			}
		}
		// The first party's document requests may carry the render's trace.
		if p.engine.propagateTrace.Load() && e.ResourceType == network.ResourceTypeDocument && !p.thirdParty(e.Request.URL) {
			p.intercept.mu.Lock()
			tp := p.intercept.egress.traceparent
			p.intercept.mu.Unlock()
			if tp != "" {
				if e.Request.Headers == nil {
					e.Request.Headers = network.Headers{}
				}
				e.Request.Headers["traceparent"] = tp
				stripped = mergeHeaders(e.Request.Headers, nil, nil)
			}
		}
		// Credentials stay with the first party.
		if !p.engine.egress.ThirdPartyCredentials && p.thirdParty(e.Request.URL) {
			if stripped = stripCredentials(e.Request.Headers); stripped != nil {
				p.markIntercepted(e.NetworkID, "credentials")
				p.engine.Stats.CredentialsStripped.Add(1)
				p.evMu.Lock()
				p.stripped++
				p.evMu.Unlock()
				// Later steps read the request headers: keep them in step.
				for k := range e.Request.Headers {
					if containsFold(credentialHeaders, k) {
						delete(e.Request.Headers, k)
					}
				}
			}
		}
	}

	if isMainDoc {
		p.intercept.mu.Lock()
		o := p.intercept.override
		if o != nil && !o.used && (o.url == "" || sameURL(o.url, e.Request.URL)) {
			o.used = true
			p.intercept.mu.Unlock()
			params := fetch.ContinueRequestParams{RequestID: e.RequestID}
			if o.method != "" {
				params.Method = o.method
			}
			if len(o.body) > 0 {
				params.PostData = o.body
			}
			if len(o.headers) > 0 {
				params.Headers = mergeHeaders(e.Request.Headers, o.headers, nil)
			}
			p.markIntercepted(e.NetworkID, "override")
			if _, err := call(ctx, p, fetch.ContinueRequest, params); err != nil {
				p.engine.log.Debug("request override failed", "error", err)
			}
			return
		}
		p.intercept.mu.Unlock()
	}

	rule := p.matchRule(e)
	if rule == nil {
		_, _ = call(ctx, p, fetch.ContinueRequest, fetch.ContinueRequestParams{RequestID: e.RequestID, Headers: stripped})
		return
	}
	p.markIntercepted(e.NetworkID, rule.ID)
	if rule.DelayMs > 0 {
		select {
		case <-time.After(time.Duration(rule.DelayMs) * time.Millisecond):
		case <-ctx.Done():
			return
		}
	}
	switch rule.Action {
	case "block":
		reason := network.ErrorReasonBlockedByClient
		if rule.ErrorReason != "" {
			reason = network.ErrorReason(rule.ErrorReason)
		}
		_, _ = call(ctx, p, fetch.FailRequest, fetch.FailRequestParams{RequestID: e.RequestID, ErrorReason: reason})
	case "fulfill":
		body := []byte(rule.Body)
		if rule.BodyBase64 {
			if decoded, err := base64.StdEncoding.DecodeString(rule.Body); err == nil {
				body = decoded
			}
		}
		headers := make([]*fetch.HeaderEntry, 0, len(rule.Headers)+1)
		hasCT := false
		for k, v := range rule.Headers {
			if strings.EqualFold(k, "content-type") {
				hasCT = true
			}
			headers = append(headers, &fetch.HeaderEntry{Name: k, Value: v})
		}
		if !hasCT {
			ct := rule.ContentType
			if ct == "" {
				ct = "text/plain; charset=utf-8"
			}
			headers = append(headers, &fetch.HeaderEntry{Name: "Content-Type", Value: ct})
		}
		_, _ = call(ctx, p, fetch.FulfillRequest, fetch.FulfillRequestParams{RequestID: e.RequestID, ResponseCode: int64(rule.Status), ResponseHeaders: headers, Body: body})
	case "modify":
		params := fetch.ContinueRequestParams{RequestID: e.RequestID}
		if rule.URL != "" {
			params.URL = rule.URL
		}
		if rule.Method != "" {
			params.Method = strings.ToUpper(rule.Method)
		}
		if rule.Body != "" {
			body := []byte(rule.Body)
			if rule.BodyBase64 {
				if decoded, err := base64.StdEncoding.DecodeString(rule.Body); err == nil {
					body = decoded
				}
			}
			params.PostData = body
		}
		if len(rule.Headers) > 0 || len(rule.RemoveHeaders) > 0 {
			params.Headers = mergeHeaders(e.Request.Headers, rule.Headers, rule.RemoveHeaders)
		} else {
			params.Headers = stripped
		}
		_, _ = call(ctx, p, fetch.ContinueRequest, params)
	default:
		_, _ = call(ctx, p, fetch.ContinueRequest, fetch.ContinueRequestParams{RequestID: e.RequestID, Headers: stripped})
	}
}

// matchRule finds the first rule matching the request and counts the hit.
func (p *Page) matchRule(e *fetch.EventRequestPaused) *InterceptRule {
	p.intercept.mu.Lock()
	defer p.intercept.mu.Unlock()
	for i, r := range p.intercept.rules {
		if len(r.ResourceTypes) > 0 && !containsFold(r.ResourceTypes, string(e.ResourceType)) {
			continue
		}
		if len(r.Methods) > 0 && !containsFold(r.Methods, e.Request.Method) {
			continue
		}
		if r.URLPattern != "" && !globMatch(r.URLPattern, e.Request.URL) {
			continue
		}
		if r.re != nil && !r.re.MatchString(e.Request.URL) {
			continue
		}
		r.Hits++
		rule := *r.InterceptRule
		if r.Once {
			p.intercept.rules = append(p.intercept.rules[:i], p.intercept.rules[i+1:]...)
		}
		return &rule
	}
	return nil
}

func (p *Page) markIntercepted(id network.RequestID, ruleID string) {
	if id == "" {
		return
	}
	p.evMu.Lock()
	if entry, ok := p.netIndex[id]; ok {
		entry.Intercepted = true
		entry.InterceptRuleID = ruleID
	}
	p.evMu.Unlock()
}

// handleAuthRequired answers HTTP authentication challenges.
func (p *Page) handleAuthRequired(e *fetch.EventAuthRequired) {
	ctx, cancel := context.WithTimeout(p.ctx, 15*time.Second)
	defer cancel()
	p.intercept.mu.Lock()
	creds := p.intercept.auth
	if e.AuthChallenge != nil && e.AuthChallenge.Source == fetch.AuthChallengeSourceProxy {
		creds = p.intercept.proxyAuth
	}
	p.intercept.mu.Unlock()
	// Page credentials answer only the first party when third-party
	// credentials are off (proxy challenges are not site challenges).
	if creds != nil && !p.engine.egress.ThirdPartyCredentials && e.AuthChallenge != nil && e.AuthChallenge.Source != fetch.AuthChallengeSourceProxy && p.thirdParty(e.Request.URL) {
		p.engine.log.Warn("authentication challenge from a third party cancelled", "page", p.ID, "url", e.Request.URL)
		p.engine.Stats.CredentialsStripped.Add(1)
		p.evMu.Lock()
		p.stripped++
		p.evMu.Unlock()
		creds = nil
	}
	resp := &fetch.AuthChallengeResponse{Response: fetch.AuthChallengeResponseResponseCancelAuth}
	if creds != nil {
		resp = &fetch.AuthChallengeResponse{Response: fetch.AuthChallengeResponseResponseProvideCredentials, Username: creds.Username, Password: creds.Password}
	}
	_, _ = call(ctx, p, fetch.ContinueWithAuth, fetch.ContinueWithAuthParams{RequestID: e.RequestID, AuthChallengeResponse: resp})
}

func mergeHeaders(existing network.Headers, set map[string]string, remove []string) []*fetch.HeaderEntry {
	out := make([]*fetch.HeaderEntry, 0, len(existing)+len(set))
	skip := map[string]bool{}
	for k := range set {
		skip[strings.ToLower(k)] = true
	}
	for _, k := range remove {
		skip[strings.ToLower(k)] = true
	}
	for k, v := range existing {
		if skip[strings.ToLower(k)] {
			continue
		}
		out = append(out, &fetch.HeaderEntry{Name: k, Value: fmt.Sprint(v)})
	}
	for k, v := range set {
		out = append(out, &fetch.HeaderEntry{Name: k, Value: v})
	}
	return out
}

func sameURL(a, b string) bool {
	return strings.TrimSuffix(a, "/") == strings.TrimSuffix(b, "/")
}

func containsFold(list []string, v string) bool {
	for _, item := range list {
		if strings.EqualFold(item, v) {
			return true
		}
	}
	return false
}

// globMatch matches s against a pattern with * (any run) and ? (one char).
func globMatch(pattern, s string) bool {
	if pattern == "" || pattern == "*" {
		return true
	}
	if len(pattern) > 4096 || len(s) > 65536 {
		return false
	}
	// Fast path for patterns that are plain prefixes/suffixes.
	if !strings.ContainsAny(pattern, "*?[\\") {
		return pattern == s
	}
	return wildcardMatch(pattern, s)
}

// wildcardMatch is an iterative glob matcher supporting * and ?. Brackets are
// treated literally to keep URL patterns simple.
func wildcardMatch(pattern, s string) bool {
	px, sx := 0, 0
	starPx, starSx := -1, -1
	for sx < len(s) {
		if px < len(pattern) && (pattern[px] == '?' || pattern[px] == s[sx]) {
			px++
			sx++
			continue
		}
		if px < len(pattern) && pattern[px] == '*' {
			starPx, starSx = px, sx
			px++
			continue
		}
		if starPx >= 0 {
			px = starPx + 1
			starSx++
			sx = starSx
			continue
		}
		return false
	}
	for px < len(pattern) && pattern[px] == '*' {
		px++
	}
	return px == len(pattern)
}

// globMatchPath is path.Match with a fallback for malformed patterns.
func globMatchPath(pattern, s string) bool {
	ok, err := path.Match(pattern, s)
	if err != nil {
		return wildcardMatch(pattern, s)
	}
	return ok
}

var resourceTypes = []string{"Document", "Stylesheet", "Image", "Media", "Font", "Script", "TextTrack", "XHR", "Fetch", "Prefetch", "EventSource", "WebSocket", "Manifest", "SignedExchange", "Ping", "CSPViolationReport", "Preflight", "FedCM", "Other"}

// canonicalResourceType normalises resource type names (case insensitive).
func canonicalResourceType(t string) string {
	for _, rt := range resourceTypes {
		if strings.EqualFold(rt, t) {
			return rt
		}
	}
	return t
}

var errorReasons = []string{"Failed", "Aborted", "TimedOut", "AccessDenied", "ConnectionClosed", "ConnectionReset", "ConnectionRefused", "ConnectionAborted", "ConnectionFailed", "NameNotResolved", "InternetDisconnected", "AddressUnreachable", "BlockedByClient", "BlockedByResponse"}

func validErrorReason(r string) bool {
	for _, er := range errorReasons {
		if er == r {
			return true
		}
	}
	return false
}

// ResourceTypes lists the resource types accepted by interception rules.
func ResourceTypes() []string { return append([]string{}, resourceTypes...) }

// ErrorReasons lists the error reasons accepted by block rules.
func ErrorReasons() []string { return append([]string{}, errorReasons...) }
