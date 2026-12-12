package api

import (
	"context"
	"encoding/json"

	"github.com/newfoundcodes/surfmonkey/internal/browser"
	"github.com/newfoundcodes/surfmonkey/internal/openapi"
)

// FindTextRequest searches text on a page.
type FindTextRequest struct {
	Text          string `json:"text" doc:"Text to find." example:"Sign in"`
	Selector      string `json:"selector,omitempty" doc:"Search inside this element."`
	CaseSensitive bool   `json:"caseSensitive,omitempty" doc:"Case sensitive search."`
	Limit         int    `json:"limit,omitempty" doc:"Maximum matches."`
	browser.FrameRef
}

// SelectorsRequest targets several elements.
type SelectorsRequest struct {
	Selectors []string `json:"selectors" doc:"Selectors (CSS, text=, role=, … chained with >>)." example:"[\".cookie-banner\",\"#chat-widget\"]"`
	Mode      string   `json:"mode,omitempty" doc:"hide, remove, highlight or show." enum:"hide,remove,highlight,show"`
	browser.FrameRef
}

// RectRequest asks for an element box.
type RectRequest struct {
	Selector       string `json:"selector" doc:"Selector (CSS, text=, role=, … chained with >>)."`
	ScrollIntoView bool   `json:"scrollIntoView,omitempty" doc:"Scroll the element into view first."`
	browser.FrameRef
}

// RectResponse is an element box.
type RectResponse struct {
	Rect    browser.Rect `json:"rect" doc:"Bounding box in document coordinates."`
	Visible bool         `json:"visible" doc:"Element is visible."`
}

// StyleRequest injects CSS.
type StyleRequest struct {
	CSS string `json:"css" doc:"CSS source." example:"body { background: white !important }"`
	ID  string `json:"id,omitempty" doc:"Id attribute of the style element."`
}

// ElementQueryResult wraps a query result.
type ElementQueryResult = browser.QueryResult

// registerPageDOMRoutes registers the routes of a page for reading and shaping the DOM.
func (s *Server) registerPageDOMRoutes(r *Router) {
	dom := []string{"DOM"}
	P := pagePath

	r.Handle("POST", P+"/dom/query", s.handleDomQuery, openapi.Op{ID: "domQuery", Summary: "Query elements", Tags: dom, Request: browser.ElementQuery{}, Responses: []openapi.Resp{{Status: 200, Description: "Elements.", Body: browser.QueryResult{}}}})
	r.Handle("POST", P+"/dom/extract", s.handleDomExtract, openapi.Op{ID: "domExtract", Summary: "Scrape structured records", Tags: dom, Request: browser.ExtractSpec{}, Responses: []openapi.Resp{{Status: 200, Description: "Records.", Body: browser.ExtractResult{}}}})
	r.Handle("POST", P+"/dom/find", s.handleDomFind, openapi.Op{ID: "domFind", Summary: "Find text", Tags: dom, Request: FindTextRequest{}, Responses: []openapi.Resp{{Status: 200, Description: "Matches.", Body: json.RawMessage{}}}})
	r.Handle("POST", P+"/dom/rect", s.handleDomRect, openapi.Op{ID: "domRect", Summary: "Get an element box", Tags: dom, Request: RectRequest{}, Responses: []openapi.Resp{{Status: 200, Description: "Box.", Body: RectResponse{}}}})
	r.Handle("POST", P+"/dom/hide", s.handleDomHide, openapi.Op{ID: "domHide", Summary: "Hide, remove, highlight or show elements", Tags: dom, Request: SelectorsRequest{}, Responses: []openapi.Resp{{Status: 200, Description: "Affected elements.", Body: CountResult{}}}})
	r.Handle("POST", P+"/dom/style", s.handleDomStyle, openapi.Op{ID: "domStyle", Summary: "Inject CSS", Tags: dom, Request: StyleRequest{}, Responses: []openapi.Resp{{Status: 200, Description: "Injected.", Body: OKResult{}}}})
	r.Handle("GET", P+"/dom/metadata", s.pageJSON("metadata", func(ctx context.Context, p *browser.Page, c *Ctx) (json.RawMessage, error) { return p.Metadata(ctx) }), openapi.Op{ID: "pageMetadata", Summary: "Get document metadata", Tags: dom, Responses: []openapi.Resp{{Status: 200, Description: "Metadata.", Body: json.RawMessage{}}}})
	r.Handle("GET", P+"/dom/links", s.pageJSON("links", func(ctx context.Context, p *browser.Page, c *Ctx) (json.RawMessage, error) {
		unique, _ := c.QueryBool("unique", false)
		limit, _ := c.QueryInt("limit", 0)
		return p.Links(ctx, unique, limit)
	}), openapi.Op{ID: "pageLinks", Summary: "List links", Tags: dom, Params: []openapi.Param{{Name: "unique", Type: "boolean", Description: "Deduplicate."}, {Name: "limit", Type: "integer", Description: "Maximum links."}}, Responses: []openapi.Resp{{Status: 200, Description: "Links.", Body: json.RawMessage{}}}})
	r.Handle("GET", P+"/dom/images", s.pageJSON("images", func(ctx context.Context, p *browser.Page, c *Ctx) (json.RawMessage, error) {
		limit, _ := c.QueryInt("limit", 0)
		return p.Images(ctx, limit)
	}), openapi.Op{ID: "pageImages", Summary: "List images", Tags: dom, Params: []openapi.Param{{Name: "limit", Type: "integer", Description: "Maximum images."}}, Responses: []openapi.Resp{{Status: 200, Description: "Images.", Body: json.RawMessage{}}}})
	r.Handle("GET", P+"/dom/tables", s.pageJSON("tables", func(ctx context.Context, p *browser.Page, c *Ctx) (json.RawMessage, error) {
		limit, _ := c.QueryInt("limit", 0)
		rows, _ := c.QueryInt("maxRows", 0)
		return p.Tables(ctx, browser.ElementRef{Selector: c.Query("selector"), FrameRef: queryFrame(c)}, limit, rows)
	}), openapi.Op{ID: "pageTables", Summary: "Extract tables", Tags: dom, Params: []openapi.Param{{Name: "selector", Description: "Table selector."}, {Name: "limit", Type: "integer", Description: "Maximum tables."}, {Name: "maxRows", Type: "integer", Description: "Maximum rows."}}, Responses: []openapi.Resp{{Status: 200, Description: "Tables.", Body: json.RawMessage{}}}})
	r.Handle("GET", P+"/dom/forms", s.pageJSON("forms", func(ctx context.Context, p *browser.Page, c *Ctx) (json.RawMessage, error) { return p.Forms(ctx) }), openapi.Op{ID: "pageForms", Summary: "Describe forms", Tags: dom, Responses: []openapi.Resp{{Status: 200, Description: "Forms.", Body: json.RawMessage{}}}})
	r.Handle("GET", P+"/dom/structured-data", s.pageJSON("structuredData", func(ctx context.Context, p *browser.Page, c *Ctx) (json.RawMessage, error) {
		return p.StructuredData(ctx)
	}), openapi.Op{ID: "pageStructuredData", Summary: "Extract structured data", Tags: dom, Responses: []openapi.Resp{{Status: 200, Description: "Structured data.", Body: json.RawMessage{}}}})
	r.Handle("GET", P+"/dom/seo", s.pageJSON("seo", func(ctx context.Context, p *browser.Page, c *Ctx) (json.RawMessage, error) { return p.SEOAudit(ctx) }), openapi.Op{ID: "pageSeo", Summary: "Run an SEO audit", Tags: dom, Responses: []openapi.Resp{{Status: 200, Description: "Audit.", Body: json.RawMessage{}}}})
	r.Handle("GET", P+"/dom/headings", s.pageJSON("headings", func(ctx context.Context, p *browser.Page, c *Ctx) (json.RawMessage, error) { return p.Headings(ctx) }), openapi.Op{ID: "pageHeadings", Summary: "List headings", Tags: dom, Responses: []openapi.Resp{{Status: 200, Description: "Headings.", Body: json.RawMessage{}}}})
	r.Handle("GET", P+"/dom/fonts", s.pageJSON("fonts", func(ctx context.Context, p *browser.Page, c *Ctx) (json.RawMessage, error) { return p.Fonts(ctx) }), openapi.Op{ID: "pageFonts", Summary: "List fonts", Tags: dom, Responses: []openapi.Resp{{Status: 200, Description: "Fonts.", Body: json.RawMessage{}}}})
}

func (s *Server) pageJSON(kind string, fn func(ctx context.Context, p *browser.Page, c *Ctx) (json.RawMessage, error)) HandlerFunc {
	return func(c *Ctx) error {
		return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
			raw, err := fn(ctx, pg, c)
			if err != nil {
				return nil, err
			}
			s.mOps.Inc(kind)
			return raw, nil
		})
	}
}

func (s *Server) handleDomQuery(c *Ctx) error {
	var q browser.ElementQuery
	if err := c.Bind(&q, false); err != nil {
		return err
	}
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) { return pg.Query(ctx, q) })
}

func (s *Server) handleDomExtract(c *Ctx) error {
	var spec browser.ExtractSpec
	if err := c.Bind(&spec, false); err != nil {
		return err
	}
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) { return pg.Extract(ctx, spec) })
}

func (s *Server) handleDomFind(c *Ctx) error {
	var o FindTextRequest
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		return pg.FindText(ctx, o.Text, browser.ElementRef{Selector: o.Selector, FrameRef: o.FrameRef}, o.CaseSensitive, o.Limit)
	})
}

func (s *Server) handleDomRect(c *Ctx) error {
	var o RectRequest
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		rect, visible, err := pg.ElementRect(ctx, browser.ElementRef{Selector: o.Selector, FrameRef: o.FrameRef}, o.ScrollIntoView)
		if err != nil {
			return nil, err
		}
		return RectResponse{Rect: *rect, Visible: visible}, nil
	})
}

func (s *Server) handleDomHide(c *Ctx) error {
	var o SelectorsRequest
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	if len(o.Selectors) == 0 {
		return BadRequest("selectors are required")
	}
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		n, err := pg.HideElements(ctx, o.Selectors, o.Mode, o.FrameRef)
		return CountResult{Count: n}, err
	})
}

func (s *Server) handleDomStyle(c *Ctx) error {
	var o StyleRequest
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	if o.CSS == "" {
		return BadRequest("css is required")
	}
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		return OKResult{OK: true}, pg.InjectStyle(ctx, o.CSS, o.ID)
	})
}
