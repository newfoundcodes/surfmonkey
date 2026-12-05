package browser

import (
	"context"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/newfoundcodes/surfmonkey/internal/telemetry"
)

// Spans for the browser work of a request: a navigation (with the final URL,
// status and redirect count) and each capture. They are children of the
// request's server span through ctx and cost nothing when tracing is off.

func startSpan(ctx context.Context, p *Page, name string, attrs ...attribute.KeyValue) (context.Context, trace.Span) {
	attrs = append(attrs, attribute.String("surfmonkey.page", p.ID), attribute.String("surfmonkey.session", p.session.ID))
	return telemetry.StartKind(ctx, telemetry.ScopeBrowser, name, trace.SpanKindClient, attrs...)
}

// Navigate loads a URL or HTML document and waits for the requested lifecycle
// event, recording the navigation in a span.
func (p *Page) Navigate(ctx context.Context, o NavigateOptions) (*NavigateResult, error) {
	attrs := []attribute.KeyValue{attribute.String("surfmonkey.wait_until", o.WaitUntil)}
	if o.URL != "" {
		attrs = append(attrs, attribute.String("url.full", telemetry.SafeURL(o.URL)))
	} else if o.HTML != "" {
		attrs = append(attrs, attribute.Int("surfmonkey.html_bytes", len(o.HTML)))
	}
	ctx, span := startSpan(ctx, p, "browser.navigate", attrs...)
	start := time.Now()
	res, err := p.navigateLocked(ctx, o)
	if fn := p.engine.onNavigation.Load(); fn != nil && *fn != nil {
		wait, _ := normaliseWaitUntil(o.WaitUntil)
		(*fn)(strings.ToLower(wait), time.Since(start), err)
	}
	if res != nil {
		span.SetAttributes(
			attribute.Int("http.response.status_code", res.Status),
			attribute.Int("surfmonkey.redirects", len(res.Redirects)),
			attribute.Int64("surfmonkey.nav_ms", res.DurationMs),
		)
		if res.URL != "" {
			span.SetAttributes(attribute.String("surfmonkey.final_url", telemetry.SafeURL(res.URL)))
		}
	}
	telemetry.End(span, err)
	return res, err
}

// Screenshot captures the page or an element, recording the capture in a span.
func (p *Page) Screenshot(ctx context.Context, o ScreenshotOptions) (*Capture, error) {
	ctx, span := startSpan(ctx, p, "browser.screenshot", attribute.String("surfmonkey.format", o.Format), attribute.Bool("surfmonkey.full_page", o.FullPage))
	cap, err := p.screenshotTraced(ctx, o)
	if cap != nil {
		span.SetAttributes(attribute.Int("surfmonkey.bytes", len(cap.Data)), attribute.Int("surfmonkey.width", cap.Width), attribute.Int("surfmonkey.height", cap.Height))
	}
	telemetry.End(span, err)
	return cap, err
}

// PDFStream prints the page for a caller that passes the document on as the browser delivers it, recording the
// print in a span. The span ends with the print: the transfer is the caller's.
func (p *Page) PDFStream(ctx context.Context, o PDFOptions) (*PDFStream, error) {
	ctx, span := startSpan(ctx, p, "browser.pdf", attribute.String("surfmonkey.format", o.Format), attribute.Bool("surfmonkey.streamed", true))
	st, err := p.pdfStreamTraced(ctx, o)
	telemetry.End(span, err)
	return st, err
}

// PDF prints the page, recording the capture in a span.
func (p *Page) PDF(ctx context.Context, o PDFOptions) (*Capture, error) {
	ctx, span := startSpan(ctx, p, "browser.pdf", attribute.String("surfmonkey.format", o.Format))
	cap, err := p.pdfTraced(ctx, o)
	if cap != nil {
		span.SetAttributes(attribute.Int("surfmonkey.bytes", len(cap.Data)))
	}
	telemetry.End(span, err)
	return cap, err
}
