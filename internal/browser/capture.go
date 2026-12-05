package browser

import (
	"context"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/dom"
	"github.com/chromedp/cdproto/emulation"
	cdpio "github.com/chromedp/cdproto/io"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"

	"github.com/newfoundcodes/surfmonkey/internal/pdfx"
	"github.com/newfoundcodes/surfmonkey/internal/urlpolicy"
)

// Capture is binary output with metadata.
type Capture struct {
	Data        []byte     `json:"-"`
	ContentType string     `json:"contentType" doc:"MIME type of the data."`
	Extension   string     `json:"extension" doc:"Suggested file extension."`
	Width       int        `json:"width,omitempty" doc:"Image width in pixels."`
	Height      int        `json:"height,omitempty" doc:"Image height in pixels."`
	Size        int        `json:"size" doc:"Size in bytes."`
	DurationMs  int64      `json:"durationMs" doc:"Capture time."`
	URL         string     `json:"url,omitempty" doc:"Page URL at capture time."`
	Title       string     `json:"title,omitempty" doc:"Page title at capture time."`
	Pages       int        `json:"pages,omitempty" doc:"Page count (PDF captures with info requested)."`
	Info        *pdfx.Info `json:"info,omitempty" doc:"Document information (PDF captures with info requested)."`
}

// normaliseScreenshotOptions validates and fills defaults.
func (p *Page) normaliseScreenshotOptions(o *ScreenshotOptions) error {
	switch strings.ToLower(o.Format) {
	case "", "png":
		o.Format = "png"
	case "jpeg", "jpg":
		o.Format = "jpeg"
	case "webp":
		o.Format = "webp"
	default:
		return NewError(CodeInvalidArgument, "unsupported image format %q", o.Format)
	}
	if o.Quality < 0 || o.Quality > 100 {
		return NewError(CodeInvalidArgument, "quality must be between 0 and 100")
	}
	if o.Quality == 0 && o.Format != "png" {
		o.Quality = 80
	}
	if o.Scale < 0 || o.Scale > 8 {
		return NewError(CodeInvalidArgument, "scale must be between 0 and 8")
	}
	if o.Clip != nil && (o.Clip.Width <= 0 || o.Clip.Height <= 0) {
		return NewError(CodeInvalidArgument, "clip width and height must be positive")
	}
	if o.ScrollDelayMs < 0 || o.ScrollDelayMs > 5000 {
		return NewError(CodeInvalidArgument, "scrollDelayMs must be between 0 and 5000")
	}
	if max := p.engine.lim().MaxWaitTimeout.Std(); o.DelayMs < 0 || time.Duration(o.DelayMs)*time.Millisecond > max {
		return NewError(CodeInvalidArgument, "delayMs must be between 0 and %d", max.Milliseconds())
	}
	switch strings.ToLower(o.Encoding) {
	case "", "binary":
		o.Encoding = "binary"
	case "base64":
		o.Encoding = "base64"
	case "json":
		o.Encoding = "json"
	default:
		return NewError(CodeInvalidArgument, "encoding must be binary, base64 or json")
	}
	return nil
}

// Screenshot captures an image of the page.
func (p *Page) screenshotTraced(ctx context.Context, o ScreenshotOptions) (*Capture, error) {
	if err := p.normaliseScreenshotOptions(&o); err != nil {
		return nil, err
	}
	var out *Capture
	err := p.Do(ctx, 0, func(ctx context.Context) error {
		var err error
		out, err = p.screenshot(ctx, o)
		return err
	})
	return out, err
}

// screenshot performs the capture. Callers hold the page lock.
func (p *Page) screenshot(ctx context.Context, o ScreenshotOptions) (*Capture, error) {
	start := time.Now()
	if err := p.prepareCapture(ctx, o.HideSelectors, o.RemoveSelectors, o.HighlightSelector, o.DisableAnimations, o.WaitForFonts == nil || *o.WaitForFonts); err != nil {
		return nil, err
	}
	if o.Media != "" || o.ColorScheme != "" {
		cur := p.Emulation()
		tmp := cur
		if o.Media != "" {
			tmp.Media = o.Media
		}
		if o.ColorScheme != "" {
			tmp.ColorScheme = o.ColorScheme
		}
		if err := p.setEmulatedMedia(ctx, tmp); err != nil {
			return nil, err
		}
		defer func() { _ = p.setEmulatedMedia(ctx, cur) }()
	}
	if len(o.MaskSelectors) > 0 || o.HideCaret {
		if _, err := p.callJS(ctx, jsMask, map[string]any{"selectors": o.MaskSelectors, "color": o.MaskColor, "hideCaret": o.HideCaret}); err != nil {
			return nil, err
		}
		defer func() { _, _ = p.callJS(ctx, jsMask, map[string]any{"remove": true}) }()
	}
	if o.ScrollToBottom {
		if err := p.scrollToBottom(ctx, o.ScrollDelayMs); err != nil {
			return nil, err
		}
	}
	if o.DelayMs > 0 {
		if err := sleepCtx(ctx, time.Duration(o.DelayMs)*time.Millisecond); err != nil {
			return nil, err
		}
	}

	params := page.CaptureScreenshotParams{Format: page.CaptureScreenshotFormat(o.Format), FromSurface: ptr(true), OptimizeForSpeed: ptr(o.OptimizeForSpeed)}
	if o.Format != "png" {
		params.Quality = ptr(int64(o.Quality))
	}
	beyond := o.FullPage || o.Clip != nil || o.Selector != ""
	if o.CaptureBeyondViewport != nil {
		beyond = *o.CaptureBeyondViewport
	}
	params.CaptureBeyondViewport = ptr(beyond)

	scale := o.Scale
	if scale == 0 {
		scale = 1
	}
	var clip *page.Viewport
	switch {
	case o.Selector != "":
		ref := ElementRef{Selector: o.Selector, FrameRef: o.FrameRef}
		if err := p.waitElementState(ctx, ref, "attached"); err != nil {
			return nil, err
		}
		rect, err := p.elementRectIn(ctx, ref, true)
		if err != nil {
			return nil, err
		}
		if rect.Width == 0 || rect.Height == 0 {
			return nil, NewError(CodeElementNotFound, "element %q has no visible box", o.Selector)
		}
		clip = &page.Viewport{X: rect.X, Y: rect.Y, Width: math.Ceil(rect.Width), Height: math.Ceil(rect.Height), Scale: scale}
		clip = padClip(clip, o.Padding)
	case o.Clip != nil:
		clip = &page.Viewport{X: o.Clip.X, Y: o.Clip.Y, Width: o.Clip.Width, Height: o.Clip.Height, Scale: scale}
		if o.Clip.Scale > 0 {
			clip.Scale = o.Clip.Scale
		}
		clip = padClip(clip, o.Padding)
	case o.FullPage:
		metrics, err := call(ctx, p, page.GetLayoutMetrics, cdp.Empty{})
		if err != nil {
			return nil, WrapError(CodeProtocol, err, "layout metrics")
		}
		size := metrics.CSSContentSize
		if size == nil {
			return nil, NewError(CodeInternal, "layout metrics unavailable")
		}
		w, h := math.Ceil(size.Width), math.Ceil(size.Height)
		if lim := float64(p.engine.lim().MaxViewportHeight); h > lim {
			h = lim
		}
		if lim := float64(p.engine.lim().MaxViewportWidth); w > lim {
			w = lim
		}
		if w == 0 || h == 0 {
			vp := p.Viewport()
			w, h = float64(vp.Width), float64(vp.Height)
		}
		clip = &page.Viewport{X: 0, Y: 0, Width: w, Height: h, Scale: scale}
	default:
		if scale != 1 {
			vp := p.Viewport()
			clip = &page.Viewport{X: 0, Y: 0, Width: float64(vp.Width), Height: float64(vp.Height), Scale: scale}
		}
	}
	if clip != nil {
		if clip.Width*clip.Scale > 16384 || clip.Height*clip.Scale > 16384 {
			return nil, NewError(CodeInvalidArgument, "resulting image would exceed 16384 pixels in one dimension; reduce scale or viewport")
		}
		params.Clip = clip
	}

	if o.OmitBackground {
		if _, err := call(ctx, p, emulation.SetDefaultBackgroundColorOverride, emulation.SetDefaultBackgroundColorOverrideParams{Color: &cdp.RGBA{R: 0, G: 0, B: 0, A: 0}}); err == nil {
			defer func() {
				_, _ = call(ctx, p, emulation.SetDefaultBackgroundColorOverride, emulation.SetDefaultBackgroundColorOverrideParams{})
			}()
		}
	}

	// A tab that is not in front gets no frames from the compositor, and the capture of one can wait for ever: a popup takes
	// the front from the page that opened it, and a page that is brought to the front takes it back. A capture asks for
	// its own tab first, as Puppeteer does. A browser that cannot do it says so when it captures.
	_, _ = call(ctx, p, page.BringToFront, cdp.Empty{})
	res, err := call(ctx, p, page.CaptureScreenshot, params)
	if err != nil {
		return nil, WrapError(CodeInternal, err, "capture screenshot")
	}
	p.engine.Stats.Screenshots.Add(1)
	p.engine.Stats.BytesCaptured.Add(int64(len(res.Data)))
	out := &Capture{Data: res.Data, ContentType: "image/" + o.Format, Extension: o.Format, Size: len(res.Data), DurationMs: time.Since(start).Milliseconds()}
	if o.Format == "jpeg" {
		out.Extension = "jpg"
	}
	out.Width, out.Height = imageSize(res.Data)
	out.URL, out.Title = p.urlAndTitle()
	return out, nil
}

// padClip grows a clip by padding CSS pixels on each side without going
// above the document origin.
func padClip(c *page.Viewport, padding float64) *page.Viewport {
	if padding <= 0 {
		return c
	}
	x := math.Max(0, c.X-padding)
	y := math.Max(0, c.Y-padding)
	return &page.Viewport{X: x, Y: y, Width: c.Width + (c.X - x) + padding, Height: c.Height + (c.Y - y) + padding, Scale: c.Scale}
}

func (p *Page) urlAndTitle() (string, string) {
	p.evMu.Lock()
	defer p.evMu.Unlock()
	return p.url, p.title
}

// prepareCapture hides/removes elements and waits for fonts.
func (p *Page) prepareCapture(ctx context.Context, hide, remove []string, highlight string, disableAnimations, waitFonts bool) error {
	if len(hide) > 0 {
		if _, err := p.callJS(ctx, jsHide, map[string]any{"selectors": hide, "mode": "hide"}); err != nil {
			return err
		}
	}
	if len(remove) > 0 {
		if _, err := p.callJS(ctx, jsHide, map[string]any{"selectors": remove, "mode": "remove"}); err != nil {
			return err
		}
	}
	if highlight != "" {
		if _, err := p.callJS(ctx, jsHide, map[string]any{"selectors": []string{highlight}, "mode": "highlight"}); err != nil {
			return err
		}
	}
	if disableAnimations {
		if _, err := p.callJS(ctx, jsDisableAnimations, nil); err != nil {
			return err
		}
	}
	if waitFonts {
		fctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		_ = chromedp.Do(fctx, chromedp.Evaluate[chromedp.Void](`document.fonts ? document.fonts.ready : Promise.resolve()`, chromedp.EvalAwaitPromise))
		cancel()
	}
	return nil
}

// scrollToBottom scrolls through the page to trigger lazy loading.
func (p *Page) scrollToBottom(ctx context.Context, delayMs int) error {
	if delayMs <= 0 {
		delayMs = 100
	}
	_, err := p.callJS(ctx, jsScrollToBottom, map[string]any{"delayMs": delayMs, "maxSteps": p.engine.lim().MaxScrollSteps})
	return err
}

// ScrollToBottom scrolls through the page with exclusive access.
func (p *Page) ScrollToBottom(ctx context.Context, delayMs int) error {
	return p.Do(ctx, 0, func(ctx context.Context) error { return p.scrollToBottom(ctx, delayMs) })
}

type elementRect struct {
	X, Y, Width, Height float64
	ViewportX           float64 `json:"viewportX"`
	ViewportY           float64 `json:"viewportY"`
	Visible             bool
}

// imageSize decodes the dimensions of png, jpeg and webp data cheaply.
func imageSize(data []byte) (int, int) {
	n := len(data)
	switch {
	case n > 24 && string(data[1:4]) == "PNG":
		return int(beUint32(data[16:20])), int(beUint32(data[20:24]))
	case n > 30 && string(data[0:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		switch string(data[12:16]) {
		case "VP8 ":
			if n > 30 {
				return int(data[26]) | int(data[27]&0x3f)<<8, int(data[28]) | int(data[29]&0x3f)<<8
			}
		case "VP8L":
			if n > 25 {
				b := data[21:25]
				w := 1 + (int(b[0]) | int(b[1]&0x3f)<<8)
				h := 1 + (int(b[1]>>6) | int(b[2])<<2 | int(b[3]&0x0f)<<10)
				return w, h
			}
		case "VP8X":
			if n > 30 {
				w := 1 + (int(data[24]) | int(data[25])<<8 | int(data[26])<<16)
				h := 1 + (int(data[27]) | int(data[28])<<8 | int(data[29])<<16)
				return w, h
			}
		}
	case n > 4 && data[0] == 0xFF && data[1] == 0xD8:
		i := 2
		for i+9 < n {
			if data[i] != 0xFF {
				i++
				continue
			}
			marker := data[i+1]
			if marker == 0xD8 || marker == 0x01 || (marker >= 0xD0 && marker <= 0xD7) {
				i += 2
				continue
			}
			segLen := int(data[i+2])<<8 | int(data[i+3])
			if (marker >= 0xC0 && marker <= 0xC3) || (marker >= 0xC5 && marker <= 0xC7) || (marker >= 0xC9 && marker <= 0xCB) || (marker >= 0xCD && marker <= 0xCF) {
				h := int(data[i+5])<<8 | int(data[i+6])
				w := int(data[i+7])<<8 | int(data[i+8])
				return w, h
			}
			i += 2 + segLen
		}
	}
	return 0, 0
}

func beUint32(b []byte) uint32 {
	return uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
}

// paper sizes in inches.
var paperSizes = map[string][2]float64{
	"letter": {8.5, 11}, "legal": {8.5, 14}, "tabloid": {11, 17}, "ledger": {17, 11},
	"a0": {33.1, 46.8}, "a1": {23.4, 33.1}, "a2": {16.54, 23.4}, "a3": {11.7, 16.54}, "a4": {8.27, 11.7}, "a5": {5.83, 8.27}, "a6": {4.13, 5.83},
}

var unitRe = regexp.MustCompile(`^\s*([0-9]*\.?[0-9]+)\s*(in|cm|mm|px|pt)?\s*$`)

// parseLength converts "10mm" style lengths to inches.
func parseLength(s string) (float64, error) {
	if strings.TrimSpace(s) == "" {
		return 0, nil
	}
	m := unitRe.FindStringSubmatch(s)
	if m == nil {
		return 0, NewError(CodeInvalidArgument, "invalid length %q (use in, cm, mm, px or pt)", s)
	}
	v, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		return 0, NewError(CodeInvalidArgument, "invalid length %q", s)
	}
	switch m[2] {
	case "", "in":
		return v, nil
	case "cm":
		return v / 2.54, nil
	case "mm":
		return v / 25.4, nil
	case "px":
		return v / 96, nil
	case "pt":
		return v / 72, nil
	}
	return v, nil
}

// pdfTraced prints the page and returns the document, held in memory: the document is asked of the browser as a
// stream, a piece at a time, and the pieces are held up to limits.maxResponseBodyBytes. PDFStream is for the
// callers that can do with the pieces as they come.
func (p *Page) pdfTraced(ctx context.Context, o PDFOptions) (*Capture, error) {
	pr, err := p.printPDF(ctx, o)
	if err != nil {
		return nil, err
	}
	data := pr.data
	if pr.handle != "" {
		if data, err = p.readPDF(ctx, pr.handle, p.engine.lim().MaxResponseBodyBytes); err != nil {
			return nil, err
		}
	}
	if o.Metadata != nil && !o.Metadata.IsZero() {
		meta := *o.Metadata
		if meta.Title == "" && pr.title != "" {
			meta.Title = pr.title
		}
		if meta.Producer == "" {
			meta.Producer = "Surfmonkey"
		}
		data, err = pdfx.SetMetadata(data, meta)
		if err != nil {
			return nil, WrapError(CodeInternal, err, "write pdf metadata")
		}
	}
	p.engine.Stats.PDFs.Add(1)
	p.engine.Stats.BytesCaptured.Add(int64(len(data)))
	out := &Capture{Data: data, ContentType: "application/pdf", Extension: "pdf", Size: len(data), DurationMs: time.Since(pr.start).Milliseconds(), URL: pr.url, Title: pr.title}
	if o.Info {
		if info, err := pdfx.Describe(ctx, data); err == nil {
			out.Info = info
			out.Pages = info.Pages
		} else {
			p.engine.log.Debug("pdf info unavailable", "error", err)
		}
	}
	return out, nil
}

// printedPDF is a document that the browser has printed: in a stream of its own, or in memory when the browser did
// not offer a stream.
type printedPDF struct {
	handle     cdpio.StreamHandle
	data       []byte
	url, title string
	start      time.Time
}

// printPDF checks the options, prepares the page and prints it. What comes back has not been read yet.
func (p *Page) printPDF(ctx context.Context, o PDFOptions) (*printedPDF, error) {
	params, err := pdfParams(o)
	if err != nil {
		return nil, err
	}
	// The document is read from a stream, a piece at a time: one message that holds all of it, in base64, is held
	// by the server in three copies before the first byte can be used, and has no bound that could be enforced.
	params.TransferMode = page.PrintToPDFTransferModeReturnAsStream
	switch strings.ToLower(o.Encoding) {
	case "", "binary", "base64", "json":
	default:
		return nil, NewError(CodeInvalidArgument, "encoding must be binary, base64 or json")
	}
	for _, sel := range append(append(append([]string{}, o.PageBreakBefore...), o.PageBreakAfter...), o.AvoidBreakInside...) {
		if strings.ContainsAny(sel, "{}") {
			return nil, NewError(CodeInvalidArgument, "page break selectors must be plain CSS selectors")
		}
	}
	if o.Metadata != nil {
		if err := o.Metadata.Validate(); err != nil {
			return nil, NewError(CodeInvalidArgument, "%v", err)
		}
	}
	if o.HeaderTemplateURL != "" {
		tpl, err := p.fetchTemplate(ctx, o.HeaderTemplateURL)
		if err != nil {
			return nil, err
		}
		params.HeaderTemplate = tpl
		params.DisplayHeaderFooter = ptr(true)
	}
	if o.FooterTemplateURL != "" {
		tpl, err := p.fetchTemplate(ctx, o.FooterTemplateURL)
		if err != nil {
			return nil, err
		}
		params.FooterTemplate = tpl
		params.DisplayHeaderFooter = ptr(true)
	}
	if *params.DisplayHeaderFooter {
		if params.HeaderTemplate == "" {
			params.HeaderTemplate = "<span></span>"
		}
		if params.FooterTemplate == "" {
			params.FooterTemplate = "<span></span>"
		}
	}
	out := &printedPDF{}
	err = p.Do(ctx, 0, func(ctx context.Context) error {
		out.start = time.Now()
		if o.EmulateMedia != "" {
			if _, err := call(ctx, p, emulation.SetEmulatedMedia, emulation.SetEmulatedMediaParams{Media: o.EmulateMedia}); err != nil {
				return WrapError(CodeInvalidArgument, err, "emulate media")
			}
		}
		if css := pdfBreakCSS(o); css != "" {
			if _, err := p.callJS(ctx, jsInjectStyle, map[string]any{"css": css, "id": "surfmonkey-pdf-breaks"}); err != nil {
				return err
			}
			defer func() {
				_, _ = p.callJS(ctx, jsHide, map[string]any{"selectors": []string{"#surfmonkey-pdf-breaks"}, "mode": "remove"})
			}()
		}
		if o.DelayMs > 0 {
			if err := sleepCtx(ctx, time.Duration(o.DelayMs)*time.Millisecond); err != nil {
				return err
			}
		}
		res, err := call(ctx, p, page.PrintToPDF, params)
		if err != nil {
			return WrapError(CodeInternal, err, "print to pdf")
		}
		out.handle, out.data = res.Stream, res.Data
		out.url, out.title = p.urlAndTitle()
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// maxTemplateRedirects is how many redirects the fetch of a template follows.
const maxTemplateRedirects = 5

// fetchTemplate downloads a header/footer template, honouring the URL policy and a modest size limit. The request is
// made by the server and the interception of the browser never sees it, so the fetch holds the rules itself: the
// host list of the session and the policy judge the URL and every hop that follows it, and the connection is
// opened by the policy when it offers to, which judges the address that it connects to.
func (p *Page) fetchTemplate(ctx context.Context, rawURL string) (string, error) {
	check := p.engine.policy.Check
	if p.session != nil {
		check = p.session.CheckURL
	}
	if err := check(ctx, rawURL); err != nil {
		return "", err
	}
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return "", NewError(CodeInvalidArgument, "template url must be http(s)")
	}
	fctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(fctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", NewError(CodeInvalidArgument, "template url: %v", err)
	}
	req.Header.Set("User-Agent", "Surfmonkey")
	transport := templateTransport(p.engine.policy, req)
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, CheckRedirect: func(next *http.Request, via []*http.Request) error {
		if len(via) > maxTemplateRedirects {
			return NewError(CodeNavigationFailed, "template %s redirects more than %d times", rawURL, maxTemplateRedirects)
		}
		return check(next.Context(), next.URL.String())
	}}
	resp, err := client.Do(req)
	if err != nil {
		// A hop or a connection that the policy refused is a refusal, and not a page that could not be reached.
		var refused *Error
		var denied *urlpolicy.DeniedError
		switch {
		case errors.As(err, &refused):
			return "", refused
		case errors.As(err, &denied):
			return "", denied
		}
		return "", WrapError(CodeNavigationFailed, err, "fetch template %s", rawURL)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 400 {
		return "", NewError(CodeHTTPError, "template %s returned %d", rawURL, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20+1))
	if err != nil {
		return "", WrapError(CodeNavigationFailed, err, "read template %s", rawURL)
	}
	if len(body) > 1<<20 {
		return "", NewError(CodeLimitExceeded, "template %s exceeds 1 MiB", rawURL)
	}
	return string(body), nil
}

// pdfBreakCSS builds the stylesheet enforcing requested page breaks.
func pdfBreakCSS(o PDFOptions) string {
	var b strings.Builder
	rule := func(selectors []string, decl string) {
		if len(selectors) == 0 {
			return
		}
		b.WriteString(strings.Join(selectors, ", "))
		b.WriteString(" { ")
		b.WriteString(decl)
		b.WriteString(" }\n")
	}
	rule(o.PageBreakBefore, "break-before: page !important; page-break-before: always !important;")
	rule(o.PageBreakAfter, "break-after: page !important; page-break-after: always !important;")
	rule(o.AvoidBreakInside, "break-inside: avoid !important; page-break-inside: avoid !important;")
	return b.String()
}

// pdfParams converts options into protocol parameters.
func pdfParams(o PDFOptions) (page.PrintToPDFParams, error) {
	params := page.PrintToPDFParams{
		Landscape:               ptr(o.Landscape),
		DisplayHeaderFooter:     ptr(o.DisplayHeaderFooter || o.HeaderTemplate != "" || o.FooterTemplate != ""),
		PrintBackground:         ptr(o.PrintBackground == nil || *o.PrintBackground),
		PreferCSSPageSize:       ptr(o.PreferCSSPageSize),
		GenerateTaggedPDF:       ptr(o.Tagged),
		GenerateDocumentOutline: ptr(o.Outline),
	}
	if o.Scale != 0 {
		if o.Scale < 0.1 || o.Scale > 2 {
			return params, NewError(CodeInvalidArgument, "scale must be between 0.1 and 2")
		}
		params.Scale = o.Scale
	}
	if o.Format != "" {
		size, ok := paperSizes[strings.ToLower(o.Format)]
		if !ok {
			return params, NewError(CodeInvalidArgument, "unknown paper format %q", o.Format)
		}
		params.PaperWidth, params.PaperHeight = size[0], size[1]
	}
	var err error
	setLen := func(dst **float64, s string) {
		if err != nil || s == "" {
			return
		}
		var v float64
		v, err = parseLength(s)
		if err == nil {
			*dst = ptr(v)
		}
	}
	if o.Width != "" {
		if params.PaperWidth, err = parseLength(o.Width); err != nil {
			return params, err
		}
	}
	if o.Height != "" {
		if params.PaperHeight, err = parseLength(o.Height); err != nil {
			return params, err
		}
	}
	if o.Margin != "" {
		setLen(&params.MarginTop, o.Margin)
		setLen(&params.MarginBottom, o.Margin)
		setLen(&params.MarginLeft, o.Margin)
		setLen(&params.MarginRight, o.Margin)
	}
	setLen(&params.MarginTop, o.MarginTop)
	setLen(&params.MarginBottom, o.MarginBottom)
	setLen(&params.MarginLeft, o.MarginLeft)
	setLen(&params.MarginRight, o.MarginRight)
	if err != nil {
		return params, err
	}
	if o.PageRanges != "" {
		if !regexp.MustCompile(`^[0-9,\s-]+$`).MatchString(o.PageRanges) {
			return params, NewError(CodeInvalidArgument, "pageRanges must look like 1-5, 8, 11-13")
		}
		params.PageRanges = o.PageRanges
	}
	if *params.DisplayHeaderFooter {
		params.HeaderTemplate = o.HeaderTemplate
		params.FooterTemplate = o.FooterTemplate
	}
	return params, nil
}

// Content returns the serialized HTML of the document, of an element, or of
// a frame's document.
func (p *Page) Content(ctx context.Context, ref ElementRef) (string, error) {
	var out string
	err := p.Do(ctx, 0, func(ctx context.Context) error {
		if ref.Selector != "" || !ref.IsMain() {
			if err := p.waitElementState(ctx, ElementRef{Selector: firstNonEmpty(ref.Selector, "html"), FrameRef: ref.FrameRef}, "attached"); err != nil {
				return err
			}
			return p.callJSFrameInto(ctx, ref.FrameRef, jsOuterHTML, map[string]any{"selector": ref.Selector}, &out)
		}
		root, err := p.documentNodeID(ctx)
		if err != nil {
			return err
		}
		res, err := call(ctx, p, dom.GetOuterHTML, dom.GetOuterHTMLParams{NodeID: root})
		if err != nil {
			return WrapError(CodeProtocol, err, "get document html")
		}
		out = res.OuterHTML
		return nil
	})
	return out, err
}

// Text returns the visible text of the document or an element.
func (p *Page) Text(ctx context.Context, ref ElementRef, textContent bool) (string, error) {
	var out string
	err := p.Do(ctx, 0, func(ctx context.Context) error {
		return p.callJSFrameInto(ctx, ref.FrameRef, jsText, map[string]any{"selector": ref.Selector, "textContent": textContent}, &out)
	})
	return out, err
}

// Title returns the document title.
func (p *Page) Title(ctx context.Context) (string, error) {
	var out string
	err := p.Do(ctx, 0, func(ctx context.Context) error {
		t, err := chromedp.Run(ctx, chromedp.Title())
		if err != nil {
			return AsError(err)
		}
		out = t
		return nil
	})
	return out, err
}

// MHTML captures the page as an MHTML archive.
func (p *Page) MHTML(ctx context.Context) (*Capture, error) {
	var out *Capture
	err := p.Do(ctx, 0, func(ctx context.Context) error {
		start := time.Now()
		res, err := call(ctx, p, page.CaptureSnapshot, page.CaptureSnapshotParams{Format: page.CaptureSnapshotFormatMhtml})
		if err != nil {
			return WrapError(CodeInternal, err, "capture mhtml")
		}
		out = &Capture{Data: []byte(res.Data), ContentType: "multipart/related", Extension: "mhtml", Size: len(res.Data), DurationMs: time.Since(start).Milliseconds()}
		out.URL, out.Title = p.urlAndTitle()
		return nil
	})
	return out, err
}

// Info returns a summary of the current document.
func (p *Page) Info(ctx context.Context) (*PageInfo, error) {
	var out PageInfo
	err := p.Do(ctx, 0, func(ctx context.Context) error {
		if err := p.callJSInto(ctx, jsPageInfo, nil, &out); err != nil {
			return err
		}
		p.evMu.Lock()
		p.title = out.Title
		if out.URL != "" {
			p.url = out.URL
		}
		p.evMu.Unlock()
		return nil
	})
	return &out, err
}

// readStream reads an IO stream handle fully.
func (p *Page) readStream(ctx context.Context, handle cdpio.StreamHandle) ([]byte, error) {
	var buf []byte
	for {
		res, err := call(ctx, p, cdpio.Read, cdpio.ReadParams{Handle: handle})
		if err != nil {
			return nil, WrapError(CodeProtocol, err, "read stream")
		}
		buf = append(buf, res.Data...)
		if res.EOF {
			break
		}
	}
	_, _ = call(ctx, p, cdpio.Close, cdpio.CloseParams{Handle: handle})
	return buf, nil
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	select {
	case <-time.After(d):
		return nil
	case <-ctx.Done():
		return waitErr(ctx, "delay")
	}
}

// templateTransport is the transport that fetches a template: the default one, with the connections opened by the
// policy when it can (urlpolicy.Policy does), so that a name that moved after the check is judged again. A proxy of
// the environment resolves the names itself and is what the connection goes to, and then there is nothing for the
// policy to open.
func templateTransport(policy URLPolicy, req *http.Request) *http.Transport {
	t := &http.Transport{Proxy: http.ProxyFromEnvironment}
	if base, ok := http.DefaultTransport.(*http.Transport); ok {
		t = base.Clone()
	}
	d, ok := policy.(interface {
		DialContext(ctx context.Context, network, addr string) (net.Conn, error)
	})
	if !ok {
		return t
	}
	if t.Proxy != nil {
		if proxy, err := t.Proxy(req); err != nil || proxy != nil {
			return t
		}
	}
	t.DialContext = d.DialContext
	return t
}
