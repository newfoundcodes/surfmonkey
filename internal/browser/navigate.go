package browser

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/breaker"
	"github.com/newfoundcodes/surfmonkey/internal/config"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
	"github.com/newfoundcodes/surfmonkey/internal/telemetry"
)

// Default URL used when rendering HTML without a base URL.
const defaultHTMLBase = "http://surfmonkey.local/"

// normaliseWaitUntil maps user input to lifecycle event names.
func normaliseWaitUntil(w string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(w)) {
	case "", "load":
		return "load", nil
	case "domcontentloaded", "dom", "domready":
		return "DOMContentLoaded", nil
	case "networkidle", "networkidle0":
		return "networkIdle", nil
	case "networkalmostidle", "networkidle2":
		return "networkAlmostIdle", nil
	case "commit":
		return "commit", nil
	case "none":
		return "none", nil
	}
	return "", NewError(CodeInvalidArgument, "unknown waitUntil %q", w)
}

// ValidateNavigateOptions checks user supplied navigation options.
func (p *Page) ValidateNavigateOptions(o *NavigateOptions) error {
	return ValidateNavigateOptions(*p.engine.lim(), o)
}

// ValidateNavigateOptions checks navigation options against limits without a page.
func ValidateNavigateOptions(limits config.LimitsConfig, o *NavigateOptions) error {
	if o.URL == "" && o.HTML == "" {
		return NewError(CodeInvalidArgument, "url or html is required")
	}
	if o.URL != "" && o.HTML != "" {
		return NewError(CodeInvalidArgument, "url and html are mutually exclusive")
	}
	if _, err := normaliseWaitUntil(o.WaitUntil); err != nil {
		return err
	}
	if o.HTML != "" && limits.MaxHTMLLength > 0 && len(o.HTML) > limits.MaxHTMLLength {
		return NewError(CodeInvalidArgument, "html exceeds %d bytes", limits.MaxHTMLLength)
	}
	if o.WaitForFunction != "" && limits.MaxScriptLength > 0 && len(o.WaitForFunction) > limits.MaxScriptLength {
		return NewError(CodeInvalidArgument, "waitForFunction exceeds %d bytes", limits.MaxScriptLength)
	}
	if limits.MaxHeaders > 0 && len(o.Headers) > limits.MaxHeaders {
		return NewError(CodeInvalidArgument, "at most %d headers are allowed", limits.MaxHeaders)
	}
	if o.Method != "" {
		switch strings.ToUpper(o.Method) {
		case "GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS":
		default:
			return NewError(CodeInvalidArgument, "unsupported method %q", o.Method)
		}
	}
	if o.URL != "" {
		u, err := url.Parse(o.URL)
		if err != nil || u.Scheme == "" {
			return NewError(CodeInvalidArgument, "url must be absolute")
		}
	}
	if o.BaseURL != "" {
		u, err := url.Parse(o.BaseURL)
		if err != nil || u.Scheme == "" || u.Host == "" {
			return NewError(CodeInvalidArgument, "baseUrl must be an absolute http(s) URL")
		}
	}
	return nil
}

// Navigate loads a URL (or HTML) and waits according to the options.
func (p *Page) navigateLocked(ctx context.Context, o NavigateOptions) (*NavigateResult, error) {
	if err := p.ValidateNavigateOptions(&o); err != nil {
		return nil, err
	}
	var result *NavigateResult
	err := p.Do(ctx, o.Timeout.Duration(), func(ctx context.Context) error {
		var err error
		result, err = p.navigate(ctx, o)
		return err
	})
	return result, err
}

// navigate performs the navigation. Callers hold the page lock.
func (p *Page) navigate(ctx context.Context, o NavigateOptions) (*NavigateResult, error) {
	start := time.Now()
	p.engine.Stats.Navigations.Add(1)
	waitUntil, _ := normaliseWaitUntil(o.WaitUntil)

	target := o.URL
	if o.HTML != "" {
		base := o.BaseURL
		if base == "" {
			base = defaultHTMLBase
		} else if err := p.session.CheckURL(ctx, base); err != nil {
			// The document itself is served locally, but sub-resources and
			// scripts of the rendered page run with the origin of baseUrl, so it
			// must pass the same policy as a navigation target.
			return nil, err
		}
		target = base
		p.setHTMLFulfill(&htmlFulfill{url: base, html: o.HTML})
	} else if err := p.session.CheckURL(ctx, target); err != nil {
		return nil, err
	}
	// The site this navigation is addressed to: credentials stay with it
	// when security.egress.thirdPartyCredentials is off, and redirect
	// counting starts afresh.
	if o.HTML != "" {
		p.setFirstParty(o.BaseURL)
	} else {
		p.setFirstParty(target)
	}
	if p.engine.propagateTrace.Load() {
		p.intercept.mu.Lock()
		p.intercept.egress.traceparent = telemetry.Traceparent(ctx)
		p.intercept.mu.Unlock()
	}
	navStart := time.Now()

	// Circuit breaker: refuse hosts that keep failing and report how this
	// navigation went. Only real navigations count, not rendered HTML.
	var breakerHost string
	if o.HTML == "" && p.engine.breaker != nil {
		breakerHost = hostOfURL(target)
		if err := p.engine.breaker.Allow(breakerHost); err != nil {
			return nil, circuitOpenError(breakerHost, err)
		}
	}
	recorded := false
	record := func(failed bool, reason string) {
		if breakerHost == "" || recorded {
			return
		}
		recorded = true
		p.engine.breaker.Record(breakerHost, failed, reason)
	}

	// Main request overrides (method, body, headers).
	if o.Method != "" || o.Body != "" || len(o.Headers) > 0 {
		ov := &requestOverride{url: target, method: strings.ToUpper(o.Method), headers: o.Headers}
		if o.Body != "" {
			if o.BodyBase64 {
				b, err := base64.StdEncoding.DecodeString(o.Body)
				if err != nil {
					return nil, NewError(CodeInvalidArgument, "body is not valid base64")
				}
				ov.body = b
			} else {
				ov.body = []byte(o.Body)
			}
			if ov.method == "" || ov.method == "GET" {
				ov.method = "POST"
			}
		}
		p.setRequestOverride(ov)
		if len(o.Headers) > 0 {
			// Also send the headers with subsequent requests of the page so that
			// authenticated sites keep working; the override only covers the document.
			if err := p.setExtraHeaders(ctx, o.Headers); err != nil {
				return nil, err
			}
		}
	}
	if err := p.syncIntercept(ctx); err != nil {
		return nil, err
	}
	defer p.clearNavigationOverrides(ctx)

	params := page.NavigateParams{URL: target}
	if o.Referer != "" {
		params.Referrer = o.Referer
	}
	res, err := call(ctx, p, page.Navigate, params)
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			record(true, "timeout")
		}
		return nil, WrapError(CodeNavigationFailed, err, "navigate to %s", target)
	}
	result := &NavigateResult{RequestedURL: target, LoaderID: string(res.LoaderID)}
	failOnNet := o.FailOnNetError == nil || *o.FailOnNetError
	if res.ErrorText != "" {
		result.ErrorText = res.ErrorText
		record(true, res.ErrorText)
		// A request the engine itself cut short (URL policy on a redirect,
		// redirect limit, size limit) fails with its own code and details
		// rather than Chromium's generic error text.
		if v := p.takeViolation(navStart); v != nil {
			p.evMu.Lock()
			result.Redirects = append([]RedirectHop{}, p.redirects[res.LoaderID]...)
			p.evMu.Unlock()
			return result, violationError(v, result)
		}
		if failOnNet {
			return result, NewError(CodeNavigationFailed, "navigation to %s failed: %s", target, res.ErrorText).WithDetails(result)
		}
	}

	if res.LoaderID != "" && waitUntil != "none" && res.ErrorText == "" {
		if err := p.waitLifecycle(ctx, res.LoaderID, waitUntil); err != nil {
			if v := p.takeViolation(navStart); v != nil {
				p.fillNavigateResult(ctx, result, res.LoaderID)
				return result, violationError(v, result)
			}
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				record(true, "timeout waiting for "+waitUntil)
			}
			return result, err
		}
		// The document may have been stopped while streaming past the size
		// limit; the lifecycle still completes in that case.
		if v := p.takeViolation(navStart); v != nil {
			p.fillNavigateResult(ctx, result, res.LoaderID)
			return result, violationError(v, result)
		}
	}
	// The document arrived: that is the breaker's verdict, whatever the
	// optional waits below make of the page.
	if status := p.mainStatus(res.LoaderID); status >= 500 {
		record(true, "http "+strconv.Itoa(status))
	} else {
		record(false, "")
	}
	if err := p.applyPostNavigationWaits(ctx, o); err != nil {
		return result, err
	}

	p.fillNavigateResult(ctx, result, res.LoaderID)
	result.DurationMs = time.Since(start).Milliseconds()
	if o.FailOnHTTPError && result.Status >= 400 {
		return result, NewError(CodeHTTPError, "document responded with HTTP %d", result.Status).WithDetails(result)
	}
	return result, nil
}

// mainStatus returns the HTTP status of the document the loader fetched
// (0 when unknown).
func (p *Page) mainStatus(loader cdp.LoaderID) int {
	p.evMu.Lock()
	defer p.evMu.Unlock()
	if resp := p.mainResponse[loader]; resp != nil {
		return int(resp.Status)
	}
	return 0
}

// hostOfURL extracts the lower-cased host (with port) of a URL.
func hostOfURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return strings.ToLower(raw)
	}
	return strings.ToLower(u.Host)
}

// circuitOpenError converts the breaker's refusal into an engine error.
func circuitOpenError(host string, err error) error {
	var oe *breaker.OpenError
	if errors.As(err, &oe) {
		return NewError(CodeHostCircuitOpen, "%s", oe.Error()).WithDetails(map[string]any{
			"host": oe.Host, "retryAfterMs": oe.RetryAfter.Milliseconds(), "since": oe.Since, "trips": oe.Trips, "manual": oe.Manual, "lastFailure": oe.LastReason,
		})
	}
	return NewError(CodeHostCircuitOpen, "navigations to %s are short-circuited: %v", host, err)
}

// waitLifecycle waits until the loader reached the lifecycle event.
func (p *Page) waitLifecycle(ctx context.Context, loader cdp.LoaderID, name string) error {
	// "load" implies DOMContentLoaded, and networkIdle implies load in Chromium,
	// so a single event suffices.
	ticker := time.NewTicker(15 * time.Millisecond)
	defer ticker.Stop()
	for {
		if p.lifecycleReached(loader, name) {
			return nil
		}
		// A document stopped by the engine (size limit) never fires load.
		if p.pendingViolation() {
			return errStoppedByEngine
		}
		// A download or a same-document navigation never reaches "load".
		if name != "commit" && p.lifecycleReached(loader, "load") && name == "DOMContentLoaded" {
			return nil
		}
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return NewError(CodeTimeout, "timed out waiting for the %s event", name)
			}
			return WrapError(CodeCanceled, ctx.Err(), "navigation canceled")
		case <-ticker.C:
		}
	}
}

// applyPostNavigationWaits runs the optional waits of a navigation.
func (p *Page) applyPostNavigationWaits(ctx context.Context, o NavigateOptions) error {
	if o.WaitForSelector != "" {
		state := "attached"
		if o.WaitForVisible {
			state = "visible"
		}
		if err := p.waitFor(ctx, WaitOptions{Selector: o.WaitForSelector, State: state}); err != nil {
			return err
		}
	}
	if o.WaitForFunction != "" {
		if err := p.waitFor(ctx, WaitOptions{Function: o.WaitForFunction}); err != nil {
			return err
		}
	}
	if o.WaitForURL != "" {
		if err := p.waitFor(ctx, WaitOptions{URL: o.WaitForURL}); err != nil {
			return err
		}
	}
	if o.WaitForTimeout > 0 {
		if err := p.waitFor(ctx, WaitOptions{DelayMs: int(o.WaitForTimeout)}); err != nil {
			return err
		}
	}
	return nil
}

// fillNavigateResult populates response metadata from the buffered events.
func (p *Page) fillNavigateResult(ctx context.Context, r *NavigateResult, loader cdp.LoaderID) {
	p.evMu.Lock()
	resp := p.mainResponse[loader]
	redirects := append([]RedirectHop{}, p.redirects[loader]...)
	url := p.url
	p.evMu.Unlock()
	r.URL = url
	r.Redirects = redirects
	if resp != nil {
		r.Status = int(resp.Status)
		r.StatusText = resp.StatusText
		r.Headers = headersToMap(resp.Headers)
		r.MimeType = resp.MimeType
		r.Charset = resp.Charset
		r.RemoteIP = resp.RemoteIPAddress
		r.RemotePort = int(resp.RemotePort)
		r.Protocol = resp.Protocol
		r.FromCache = resp.FromDiskCache || resp.FromPrefetchCache
		if resp.URL != "" && r.URL == "" {
			r.URL = resp.URL
		}
		r.TLS = tlsInfo(resp)
	}
	if title, err := chromedp.Run(ctx, chromedp.Title()); err == nil {
		r.Title = title
		p.evMu.Lock()
		p.title = title
		p.evMu.Unlock()
	}
	if r.URL == "" {
		if loc, err := chromedp.Run(ctx, chromedp.Location()); err == nil {
			r.URL = loc
		}
	}
	if t, err := p.timing(ctx); err == nil {
		r.Timing = t
	}
}

func tlsInfo(resp *network.Response) *TLSInfo {
	if resp == nil || resp.SecurityDetails == nil {
		return nil
	}
	d := resp.SecurityDetails
	return &TLSInfo{
		Protocol:             d.Protocol,
		Cipher:               d.Cipher,
		KeyExchange:          d.KeyExchange,
		Issuer:               d.Issuer,
		SubjectName:          d.SubjectName,
		SANList:              d.SanList,
		ValidFrom:            int64(d.ValidFrom),
		ValidTo:              int64(d.ValidTo),
		CertificateID:        int64(d.CertificateID),
		SecurityState:        string(resp.SecurityState),
		EncryptedClientHello: d.EncryptedClientHello,
	}
}

// timing reads navigation timing from the page.
func (p *Page) timing(ctx context.Context) (*NavigationTiming, error) {
	raw, err := p.callJS(ctx, jsTiming, nil)
	if err != nil {
		return nil, err
	}
	var t NavigationTiming
	if err := json.Unmarshal(raw, &t); err != nil {
		return nil, err
	}
	return &t, nil
}

// Reload reloads the current document.
func (p *Page) Reload(ctx context.Context, ignoreCache bool, waitUntil string, timeout time.Duration) (*NavigateResult, error) {
	wu, err := normaliseWaitUntil(waitUntil)
	if err != nil {
		return nil, err
	}
	var result *NavigateResult
	err = p.Do(ctx, timeout, func(ctx context.Context) error {
		start := time.Now()
		before := p.currentLoaderID()
		if _, err := call(ctx, p, page.Reload, page.ReloadParams{IgnoreCache: ptr(ignoreCache)}); err != nil {
			return WrapError(CodeNavigationFailed, err, "reload")
		}
		loader, err := p.waitNewLoader(ctx, before)
		if err != nil {
			return err
		}
		if wu != "none" {
			if err := p.waitLifecycle(ctx, loader, wu); err != nil {
				return err
			}
		}
		result = &NavigateResult{LoaderID: string(loader)}
		p.fillNavigateResult(ctx, result, loader)
		result.DurationMs = time.Since(start).Milliseconds()
		return nil
	})
	return result, err
}

// waitNewLoader waits until a navigation with a new loader id started.
func (p *Page) waitNewLoader(ctx context.Context, before cdp.LoaderID) (cdp.LoaderID, error) {
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		cur := p.currentLoaderID()
		if cur != "" && cur != before {
			return cur, nil
		}
		select {
		case <-ctx.Done():
			return "", NewError(CodeTimeout, "navigation did not start")
		case <-ticker.C:
		}
	}
}

// HistoryEntry is one entry of the navigation history.
type HistoryEntry struct {
	ID             int64  `json:"id" doc:"Entry id usable with the history navigation endpoint."`
	URL            string `json:"url" doc:"Entry URL."`
	UserTypedURL   string `json:"userTypedUrl,omitempty" doc:"URL as typed by the user."`
	Title          string `json:"title" doc:"Entry title."`
	TransitionType string `json:"transitionType,omitempty" doc:"How the entry was reached."`
	Current        bool   `json:"current" doc:"Entry is the current one."`
}

// NavigationHistory returns the history of the tab.
func (p *Page) NavigationHistory(ctx context.Context) ([]HistoryEntry, error) {
	var out []HistoryEntry
	err := p.Do(ctx, 0, func(ctx context.Context) error {
		res, err := call(ctx, p, page.GetNavigationHistory, cdp.Empty{})
		if err != nil {
			return WrapError(CodeProtocol, err, "get navigation history")
		}
		for i, e := range res.Entries {
			out = append(out, HistoryEntry{ID: e.ID, URL: e.URL, UserTypedURL: e.UserTypedURL, Title: e.Title, TransitionType: string(e.TransitionType), Current: int64(i) == res.CurrentIndex})
		}
		return nil
	})
	return out, err
}

// historyStep navigates back (-1) or forward (+1) or to an entry id.
func (p *Page) historyStep(ctx context.Context, delta int, entryID int64, waitUntil string, timeout time.Duration) (*NavigateResult, error) {
	wu, err := normaliseWaitUntil(waitUntil)
	if err != nil {
		return nil, err
	}
	var result *NavigateResult
	err = p.Do(ctx, timeout, func(ctx context.Context) error {
		start := time.Now()
		hist, err := call(ctx, p, page.GetNavigationHistory, cdp.Empty{})
		if err != nil {
			return WrapError(CodeProtocol, err, "get navigation history")
		}
		id := entryID
		if delta != 0 {
			idx := int(hist.CurrentIndex) + delta
			if idx < 0 || idx >= len(hist.Entries) {
				return NewError(CodeConflict, "no history entry in that direction")
			}
			id = hist.Entries[idx].ID
		} else if !slices.ContainsFunc(hist.Entries, func(e *page.NavigationEntry) bool { return e.ID == id }) {
			// An id the page never had is a mistake of the caller, and not a navigation that failed.
			return NewError(CodeNotFound, "the page has no history entry %d", id)
		}
		before := p.currentLoaderID()
		if _, err := call(ctx, p, page.NavigateToHistoryEntry, page.NavigateToHistoryEntryParams{EntryID: id}); err != nil {
			return WrapError(CodeNavigationFailed, err, "navigate history")
		}
		result = &NavigateResult{}
		// Same-document history moves produce no loader; wait briefly for either.
		waitCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		loader, lerr := p.waitNewLoader(waitCtx, before)
		cancel()
		if lerr == nil {
			result.LoaderID = string(loader)
			if wu != "none" {
				if err := p.waitLifecycle(ctx, loader, wu); err != nil {
					return err
				}
			}
			p.fillNavigateResult(ctx, result, loader)
		} else {
			p.fillNavigateResult(ctx, result, before)
		}
		result.DurationMs = time.Since(start).Milliseconds()
		return nil
	})
	return result, err
}

// Back navigates to the previous history entry.
func (p *Page) Back(ctx context.Context, waitUntil string, timeout time.Duration) (*NavigateResult, error) {
	return p.historyStep(ctx, -1, 0, waitUntil, timeout)
}

// Forward navigates to the next history entry.
func (p *Page) Forward(ctx context.Context, waitUntil string, timeout time.Duration) (*NavigateResult, error) {
	return p.historyStep(ctx, 1, 0, waitUntil, timeout)
}

// GoToHistoryEntry navigates to a specific entry.
func (p *Page) GoToHistoryEntry(ctx context.Context, id int64, waitUntil string, timeout time.Duration) (*NavigateResult, error) {
	return p.historyStep(ctx, 0, id, waitUntil, timeout)
}

// Stop stops loading.
func (p *Page) Stop(ctx context.Context) error {
	return p.Do(ctx, 0, func(ctx context.Context) error {
		if _, err := call(ctx, p, page.StopLoading, cdp.Empty{}); err != nil {
			return WrapError(CodeProtocol, err, "stop loading")
		}
		return nil
	})
}

// BringToFront activates the tab.
func (p *Page) BringToFront(ctx context.Context) error {
	return p.Do(ctx, 0, func(ctx context.Context) error {
		if _, err := call(ctx, p, page.BringToFront, cdp.Empty{}); err != nil {
			return WrapError(CodeProtocol, err, "bring to front")
		}
		return nil
	})
}

// WaitForNavigation waits for the next navigation to start and reach the
// lifecycle event.
func (p *Page) WaitForNavigation(ctx context.Context, waitUntil string, timeout time.Duration) (*NavigateResult, error) {
	var out *NavigateResult
	err := p.Do(ctx, timeout, func(ctx context.Context) error {
		res, err := p.waitNavigationAfter(ctx, p.currentLoaderID(), waitUntil)
		if err != nil {
			return err
		}
		out = res
		return nil
	})
	return out, err
}
