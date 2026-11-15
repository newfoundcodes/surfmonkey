package browser

import (
	"context"
	"encoding/json"
)

// QueryResult is the outcome of a DOM query.
type QueryResult struct {
	Total    int           `json:"total" doc:"Elements matched before applying the limit."`
	Count    int           `json:"count" doc:"Elements returned."`
	Elements []ElementInfo `json:"elements" doc:"Serialized elements."`
}

// Query finds elements.
func (p *Page) Query(ctx context.Context, q ElementQuery) (*QueryResult, error) {
	if q.Selector == "" && q.XPath == "" {
		return nil, NewError(CodeInvalidArgument, "selector or xpath is required")
	}
	if q.Limit <= 0 {
		q.Limit = 100
	}
	if q.Limit > 5000 {
		q.Limit = 5000
	}
	var out QueryResult
	err := p.Do(ctx, 0, func(ctx context.Context) error { return p.callJSFrameInto(ctx, q.FrameRef, jsQuery, q, &out) })
	return &out, err
}

// ExtractResult is the outcome of a structured scrape.
type ExtractResult struct {
	Total int               `json:"total" doc:"Items matched before applying the limit."`
	Count int               `json:"count" doc:"Items returned."`
	Items []json.RawMessage `json:"items" doc:"Extracted records."`
}

// Extract scrapes structured data.
func (p *Page) Extract(ctx context.Context, spec ExtractSpec) (*ExtractResult, error) {
	if len(spec.Fields) == 0 {
		return nil, NewError(CodeInvalidArgument, "at least one field is required")
	}
	for i, f := range spec.Fields {
		if f.Name == "" {
			return nil, NewError(CodeInvalidArgument, "fields[%d].name is required", i)
		}
	}
	var out ExtractResult
	err := p.Do(ctx, 0, func(ctx context.Context) error { return p.callJSFrameInto(ctx, spec.FrameRef, jsExtract, spec, &out) })
	return &out, err
}

// Links lists anchors.
func (p *Page) Links(ctx context.Context, unique bool, limit int) (json.RawMessage, error) {
	return p.jsResult(ctx, jsLinks, map[string]any{"unique": unique, "limit": limit})
}

// Images lists images.
func (p *Page) Images(ctx context.Context, limit int) (json.RawMessage, error) {
	return p.jsResult(ctx, jsImages, map[string]any{"limit": limit})
}

// Metadata returns document metadata (title, meta tags, Open Graph, JSON-LD...).
func (p *Page) Metadata(ctx context.Context) (json.RawMessage, error) {
	return p.jsResult(ctx, jsMetadata, nil)
}

// Tables extracts HTML tables.
func (p *Page) Tables(ctx context.Context, ref ElementRef, limit, maxRows int) (json.RawMessage, error) {
	return p.jsResultIn(ctx, ref.FrameRef, jsTables, map[string]any{"selector": ref.Selector, "limit": limit, "maxRows": maxRows})
}

// Forms describes forms and fields.
func (p *Page) Forms(ctx context.Context) (json.RawMessage, error) {
	return p.jsResult(ctx, jsForms, nil)
}

// StructuredData extracts JSON-LD, microdata and RDFa.
func (p *Page) StructuredData(ctx context.Context) (json.RawMessage, error) {
	return p.jsResult(ctx, jsStructured, nil)
}

// SEOAudit runs the on-page SEO checks.
func (p *Page) SEOAudit(ctx context.Context) (json.RawMessage, error) {
	return p.jsResult(ctx, jsSEO, nil)
}

// Headings lists the heading outline.
func (p *Page) Headings(ctx context.Context) (json.RawMessage, error) {
	return p.jsResult(ctx, jsHeadings, nil)
}

// Fonts lists declared and computed fonts.
func (p *Page) Fonts(ctx context.Context) (json.RawMessage, error) {
	return p.jsResult(ctx, jsFonts, nil)
}

// FindText searches visible text.
func (p *Page) FindText(ctx context.Context, text string, ref ElementRef, caseSensitive bool, limit int) (json.RawMessage, error) {
	if text == "" {
		return nil, NewError(CodeInvalidArgument, "text is required")
	}
	return p.jsResultIn(ctx, ref.FrameRef, jsFindText, map[string]any{"text": text, "selector": ref.Selector, "caseSensitive": caseSensitive, "limit": limit})
}

// HideElements hides, removes or highlights elements.
func (p *Page) HideElements(ctx context.Context, selectors []string, mode string, frame FrameRef) (int, error) {
	switch mode {
	case "", "hide", "remove", "highlight", "show":
	default:
		return 0, NewError(CodeInvalidArgument, "mode must be hide, remove, highlight or show")
	}
	var n int
	err := p.Do(ctx, 0, func(ctx context.Context) error {
		return p.callJSFrameInto(ctx, frame, jsHide, map[string]any{"selectors": selectors, "mode": mode}, &n)
	})
	return n, err
}

// InjectStyle appends a style element to the current document.
func (p *Page) InjectStyle(ctx context.Context, css, id string) error {
	if l := p.engine.limits.MaxScriptLength; l > 0 && len(css) > l {
		return NewError(CodeInvalidArgument, "css exceeds %d bytes", l)
	}
	return p.Do(ctx, 0, func(ctx context.Context) error {
		_, err := p.callJS(ctx, jsInjectStyle, map[string]any{"css": css, "id": id})
		return err
	})
}

// jsResult runs a page function with exclusive access and returns raw JSON.
func (p *Page) jsResult(ctx context.Context, fn string, args any) (json.RawMessage, error) {
	return p.jsResultIn(ctx, FrameRef{}, fn, args)
}

// jsResultIn is jsResult scoped to a frame.
func (p *Page) jsResultIn(ctx context.Context, frame FrameRef, fn string, args any) (json.RawMessage, error) {
	var out json.RawMessage
	err := p.Do(ctx, 0, func(ctx context.Context) error {
		raw, err := p.callJSFrame(ctx, frame, fn, args)
		if err != nil {
			return err
		}
		out = raw
		return nil
	})
	return out, err
}

// ElementRect returns the bounding box of an element. For elements inside
// frames the box is translated into main-frame coordinates.
func (p *Page) ElementRect(ctx context.Context, ref ElementRef, scroll bool) (*Rect, bool, error) {
	var rect *Rect
	var visible bool
	err := p.Do(ctx, 0, func(ctx context.Context) error {
		r, err := p.elementRectIn(ctx, ref, scroll)
		if err != nil {
			return err
		}
		rect = &Rect{X: r.X, Y: r.Y, Width: r.Width, Height: r.Height}
		visible = r.Visible
		return nil
	})
	return rect, visible, err
}
