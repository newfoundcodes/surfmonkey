package browser

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"golang.org/x/net/publicsuffix"
)

// Egress controls beyond the URL policy: a redirect limit, a per-resource
// size limit and a mode that keeps client supplied credentials with the
// site a navigation was addressed to. They ride on the Fetch interception
// the URL policy already uses.

// egressViolation records why the engine cut a request short, so the
// navigation that triggered it can fail with a precise error instead of
// Chromium's generic net::ERR_BLOCKED_BY_CLIENT.
type egressViolation struct {
	code    string
	message string
	details map[string]any
	at      time.Time
}

// egressState lives inside interceptState and is guarded by its mutex.
type egressState struct {
	// firstParty is the registrable domain of the URL the current
	// navigation was addressed to; "" before the first navigation.
	firstParty string
	// docHops counts document requests seen per network request id: the
	// first request is hop 0, every redirect adds one.
	docHops map[network.RequestID]int
	// streamed tracks bytes received for responses that declared no length.
	streamed map[network.RequestID]int64
	// unsized remembers which requests arrived without a Content-Length.
	unsized map[network.RequestID]bool
	// stopped is set once the page was stopped for an oversized document.
	stopped bool
	// started is when the current navigation began.
	started time.Time
	// traceparent is handed to the first party's document requests when
	// telemetry.tracing.propagateToTargets is on.
	traceparent string
	last        *egressViolation
}

// egressActive reports whether any egress control needs interception.
func (p *Page) egressActive() bool {
	l := p.engine.limits
	return l.MaxRedirects > 0 || l.MaxResourceBytes > 0 || !p.engine.egress.ThirdPartyCredentials || p.engine.propagateTrace.Load()
}

// responseStage reports whether Fetch must also pause at the response stage.
func (p *Page) responseStage() bool { return p.engine.limits.MaxResourceBytes > 0 }

// setFirstParty records the site a navigation is addressed to, and the trace
// context to hand to it when telemetry.tracing.propagateToTargets is on.
func (p *Page) setFirstParty(rawURL string) {
	site := siteOf(rawURL)
	p.intercept.mu.Lock()
	p.intercept.egress.firstParty = site
	p.intercept.egress.docHops = nil
	p.intercept.egress.stopped = false
	p.intercept.egress.started = time.Now()
	p.intercept.mu.Unlock()
}

// noteViolation stores the most recent cut-off.
func (p *Page) noteViolation(code, message string, details map[string]any) {
	p.intercept.mu.Lock()
	p.intercept.egress.last = &egressViolation{code: code, message: message, details: details, at: time.Now()}
	p.intercept.mu.Unlock()
}

// errStoppedByEngine is returned by waits that cannot complete because the
// engine cut the document short; navigate turns it into the violation.
var errStoppedByEngine = NewError(CodeResourceTooLarge, "loading was stopped by the engine")

// pendingViolation reports whether a cut-off happened during the current
// navigation.
func (p *Page) pendingViolation() bool {
	p.intercept.mu.Lock()
	defer p.intercept.mu.Unlock()
	v := p.intercept.egress.last
	return v != nil && !v.at.Before(p.intercept.egress.started)
}

// takeViolation returns and clears the most recent cut-off, if it happened
// after since.
func (p *Page) takeViolation(since time.Time) *egressViolation {
	p.intercept.mu.Lock()
	defer p.intercept.mu.Unlock()
	v := p.intercept.egress.last
	if v == nil || v.at.Before(since) {
		return nil
	}
	p.intercept.egress.last = nil
	return v
}

// violationError converts a cut-off into an engine error carrying the
// navigation result as details.
func violationError(v *egressViolation, result *NavigateResult) error {
	details := map[string]any{}
	for k, val := range v.details {
		details[k] = val
	}
	if result != nil {
		details["navigation"] = result
	}
	return NewError(v.code, "%s", v.message).WithDetails(details)
}

// siteOf returns the registrable domain (eTLD+1) of a URL's host, the host
// itself for IP addresses and single labels, and "" when there is no host.
func siteOf(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil || u.Hostname() == "" {
		return ""
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if site, err := publicsuffix.EffectiveTLDPlusOne(host); err == nil {
		return site
	}
	return host
}

// thirdParty reports whether a URL belongs to another site than the one
// the navigation was addressed to.
func (p *Page) thirdParty(rawURL string) bool {
	p.intercept.mu.Lock()
	fp := p.intercept.egress.firstParty
	p.intercept.mu.Unlock()
	if fp == "" {
		return false
	}
	site := siteOf(rawURL)
	return site != "" && site != fp
}

// credentialHeaders are the client supplied headers kept from third parties.
var credentialHeaders = []string{"authorization", "proxy-authorization", "cookie"}

// stripCredentials removes credential headers from a paused third-party
// request. It returns the remaining headers when any were removed, nil
// otherwise.
func stripCredentials(h network.Headers) []*fetch.HeaderEntry {
	var removed bool
	for k := range h {
		if containsFold(credentialHeaders, k) {
			removed = true
			break
		}
	}
	if !removed {
		return nil
	}
	return mergeHeaders(h, nil, credentialHeaders)
}

// countRedirect registers a document request and reports the number of
// redirects that led to it.
func (p *Page) countRedirect(id network.RequestID) int {
	if id == "" {
		return 0
	}
	p.intercept.mu.Lock()
	defer p.intercept.mu.Unlock()
	eg := &p.intercept.egress
	if eg.docHops == nil || len(eg.docHops) > 512 {
		eg.docHops = map[network.RequestID]int{}
	}
	eg.docHops[id]++
	return eg.docHops[id] - 1
}

// handlePausedResponse enforces limits.maxResourceBytes on a response
// paused at the response stage.
func (p *Page) handlePausedResponse(ctx context.Context, e *fetch.EventRequestPaused) {
	max := p.engine.limits.MaxResourceBytes
	if max > 0 && e.ResponseErrorReason == "" {
		var length int64 = -1
		for _, h := range e.ResponseHeaders {
			if strings.EqualFold(h.Name, "content-length") {
				if n, err := strconv.ParseInt(strings.TrimSpace(h.Value), 10, 64); err == nil {
					length = n
				}
			}
		}
		if length > max {
			isDoc := e.ResourceType == network.ResourceTypeDocument
			p.engine.log.Warn("response refused: larger than limits.maxResourceBytes", "page", p.ID, "url", e.Request.URL, "bytes", length, "limit", max)
			p.markIntercepted(e.NetworkID, "size")
			if isDoc {
				p.noteViolation(CodeResourceTooLarge, "the document at "+e.Request.URL+" declares "+strconv.FormatInt(length, 10)+" bytes, more than limits.maxResourceBytes ("+strconv.FormatInt(max, 10)+")", map[string]any{"url": e.Request.URL, "bytes": length, "limit": max})
			}
			p.engine.Stats.Oversize.Add(1)
			p.evMu.Lock()
			p.oversize++
			p.evMu.Unlock()
			_, _ = call(ctx, p, fetch.FailRequest, fetch.FailRequestParams{RequestID: e.RequestID, ErrorReason: network.ErrorReasonBlockedByResponse})
			return
		}
		if length < 0 && e.NetworkID != "" {
			p.intercept.mu.Lock()
			if p.intercept.egress.unsized == nil || len(p.intercept.egress.unsized) > 2048 {
				p.intercept.egress.unsized = map[network.RequestID]bool{}
				p.intercept.egress.streamed = map[network.RequestID]int64{}
			}
			p.intercept.egress.unsized[e.NetworkID] = true
			p.intercept.mu.Unlock()
		}
	}
	if _, err := call(ctx, p, fetch.ContinueResponse, fetch.ContinueResponseParams{RequestID: e.RequestID}); err != nil {
		_, _ = call(ctx, p, fetch.ContinueRequest, fetch.ContinueRequestParams{RequestID: e.RequestID})
	}
}

// onDataReceived accounts bytes of responses without a declared length and
// stops the page when the document streams past the limit. Sub-resources
// cannot be cut individually once they stream (CDP offers no handle on a
// response body in flight); they are counted in oversize and reported.
func (p *Page) onDataReceived(e *network.EventDataReceived) {
	max := p.engine.limits.MaxResourceBytes
	if max <= 0 {
		return
	}
	p.intercept.mu.Lock()
	eg := &p.intercept.egress
	if !eg.unsized[e.RequestID] {
		p.intercept.mu.Unlock()
		return
	}
	if eg.streamed == nil {
		eg.streamed = map[network.RequestID]int64{}
	}
	// Chromium reports encodedDataLength only at loadingFinished for many
	// responses; the decoded dataLength is always there.
	n := e.EncodedDataLength
	if n <= 0 {
		n = e.DataLength
	}
	eg.streamed[e.RequestID] += n
	total := eg.streamed[e.RequestID]
	over := total > max
	if over {
		delete(eg.unsized, e.RequestID)
		delete(eg.streamed, e.RequestID)
	}
	stopped := eg.stopped
	p.intercept.mu.Unlock()
	if !over {
		return
	}
	p.evMu.Lock()
	entry := p.netIndex[e.RequestID]
	isDoc := entry != nil && entry.ResourceType == string(network.ResourceTypeDocument)
	url := ""
	if entry != nil {
		url = entry.URL
		entry.Intercepted = true
		entry.InterceptRuleID = "size"
	}
	p.oversize++
	p.evMu.Unlock()
	p.engine.Stats.Oversize.Add(1)
	p.engine.log.Warn("response streamed past limits.maxResourceBytes", "page", p.ID, "url", url, "bytes", total, "limit", max, "document", isDoc)
	if !isDoc || stopped {
		return
	}
	p.intercept.mu.Lock()
	p.intercept.egress.stopped = true
	p.intercept.mu.Unlock()
	p.noteViolation(CodeResourceTooLarge, "the document at "+url+" streamed more than limits.maxResourceBytes ("+strconv.FormatInt(max, 10)+" bytes); loading was stopped", map[string]any{"url": url, "bytes": total, "limit": max})
	// Event handlers must not block on the protocol: stop from a goroutine.
	go func() {
		ctx, cancel := context.WithTimeout(p.ctx, 5*time.Second)
		defer cancel()
		_, _ = call(ctx, p, page.StopLoading, cdp.Empty{})
	}()
}

// OversizeResources returns how many responses exceeded limits.maxResourceBytes.
func (p *Page) OversizeResources() int {
	p.evMu.Lock()
	defer p.evMu.Unlock()
	return p.oversize
}

// SiteOf exposes siteOf for tests and tooling.
func SiteOf(rawURL string) string { return siteOf(rawURL) }
