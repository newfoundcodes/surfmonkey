package api

import (
	"context"
	"encoding/json"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/browser"
)

// domSteps are the step types for capturing the page and reading and shaping its DOM.
func domSteps() []*stepDef {
	return []*stepDef{
		{Name: "screenshot", Description: "Capture a screenshot (base64 in the result).", Params: browser.ScreenshotOptions{}, Returns: "CaptureEnvelope", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[browser.ScreenshotOptions](raw)
			if err != nil {
				return nil, err
			}
			cap, err := p.Screenshot(ctx, o)
			if err != nil {
				return nil, err
			}
			return envelope(cap, nil), nil
		}},
		{Name: "pdf", Description: "Print to PDF (base64 in the result).", Params: browser.PDFOptions{}, Returns: "CaptureEnvelope", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[browser.PDFOptions](raw)
			if err != nil {
				return nil, err
			}
			cap, err := p.PDF(ctx, o)
			if err != nil {
				return nil, err
			}
			return envelope(cap, nil), nil
		}},
		{Name: "mhtml", Description: "Capture an MHTML archive (base64 in the result).", Returns: "CaptureEnvelope", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			cap, err := p.MHTML(ctx)
			if err != nil {
				return nil, err
			}
			return envelope(cap, nil), nil
		}},
		{Name: "content", Description: "Return the document HTML.", Params: ContentParams{}, Returns: "string", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[ContentParams](raw)
			if err != nil {
				return nil, err
			}
			return p.Content(ctx, browser.ElementRef{Selector: o.Selector, FrameRef: o.FrameRef})
		}},
		{Name: "text", Description: "Return the visible text.", Params: ContentParams{}, Returns: "string", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[ContentParams](raw)
			if err != nil {
				return nil, err
			}
			return p.Text(ctx, browser.ElementRef{Selector: o.Selector, FrameRef: o.FrameRef}, o.TextContent)
		}},
		{Name: "info", Description: "Return a summary of the document.", Returns: "PageInfo", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			return p.Info(ctx)
		}},
		{Name: "metadata", Description: "Return title, meta tags, Open Graph and JSON-LD.", Returns: "object", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			return p.Metadata(ctx)
		}},
		{Name: "links", Description: "List links.", Params: LinksParams{}, Returns: "object", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[LinksParams](raw)
			if err != nil {
				return nil, err
			}
			return p.Links(ctx, o.Unique, o.Limit)
		}},
		{Name: "images", Description: "List images.", Params: LimitParams{}, Returns: "object", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[LimitParams](raw)
			if err != nil {
				return nil, err
			}
			return p.Images(ctx, o.Limit)
		}},
		{Name: "tables", Description: "Extract tables.", Params: TablesParams{}, Returns: "object", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[TablesParams](raw)
			if err != nil {
				return nil, err
			}
			return p.Tables(ctx, browser.ElementRef{Selector: o.Selector, FrameRef: o.FrameRef}, o.Limit, o.MaxRows)
		}},
		{Name: "forms", Description: "Describe forms and fields.", Returns: "object", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			return p.Forms(ctx)
		}},
		{Name: "structuredData", Description: "Extract JSON-LD, microdata and RDFa.", Returns: "object", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			return p.StructuredData(ctx)
		}},
		{Name: "seo", Description: "Run the SEO audit.", Returns: "object", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			return p.SEOAudit(ctx)
		}},
		{Name: "headings", Description: "List headings.", Returns: "array", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			return p.Headings(ctx)
		}},
		{Name: "find", Description: "Search visible text.", Params: FindParams{}, Returns: "object", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[FindParams](raw)
			if err != nil {
				return nil, err
			}
			return p.FindText(ctx, o.Text, browser.ElementRef{Selector: o.Selector, FrameRef: o.FrameRef}, o.CaseSensitive, o.Limit)
		}},
		{Name: "query", Description: "Query elements.", Params: browser.ElementQuery{}, Returns: "QueryResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[browser.ElementQuery](raw)
			if err != nil {
				return nil, err
			}
			return p.Query(ctx, o)
		}},
		{Name: "extract", Description: "Scrape structured records.", Params: browser.ExtractSpec{}, Returns: "ExtractResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[browser.ExtractSpec](raw)
			if err != nil {
				return nil, err
			}
			return p.Extract(ctx, o)
		}},
		{Name: "injectStyle", Description: "Append a style element.", Params: StyleParams{}, Returns: "OKResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[StyleParams](raw)
			if err != nil {
				return nil, err
			}
			return OKResult{OK: true}, p.InjectStyle(ctx, o.CSS, o.ID)
		}},
		{Name: "hide", Description: "Hide elements.", Params: SelectorsParams{}, Returns: "CountResult", run: hideStep("hide")},
		{Name: "remove", Description: "Remove elements.", Params: SelectorsParams{}, Returns: "CountResult", run: hideStep("remove")},
		{Name: "highlight", Description: "Outline elements.", Params: SelectorsParams{}, Returns: "CountResult", run: hideStep("highlight")},
	}
}
