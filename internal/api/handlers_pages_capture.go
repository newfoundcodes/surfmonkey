package api

import (
	"bytes"
	"context"
	"encoding/json"

	"github.com/newfoundcodes/surfmonkey/internal/browser"
	"github.com/newfoundcodes/surfmonkey/internal/htmltemplate"
	"github.com/newfoundcodes/surfmonkey/internal/openapi"
)

// PageContentResponse carries HTML or text of a page.
type PageContentResponse struct {
	Content string `json:"content" doc:"HTML or text."`
	Length  int    `json:"length" doc:"Length in bytes."`
	URL     string `json:"url" doc:"Current URL."`
}

// SetContentRequest replaces the document.
type SetContentRequest struct {
	HTML           string          `json:"html" doc:"Document HTML."`
	TemplateData   json.RawMessage `json:"templateData,omitempty" doc:"When set, html is a Go html/template rendered with this JSON as the data (dot), with the same helpers as the one-shot endpoints."`
	TemplateStrict bool            `json:"templateStrict,omitempty" doc:"Fail the request when the template references a missing key."`
}

// registerPageCaptureRoutes registers the routes of a page for screenshots, PDF, MHTML and the document as text.
func (s *Server) registerPageCaptureRoutes(r *Router) {
	cap := []string{"Page Capture"}
	P := pagePath

	shot := openapi.Op{ID: "pageScreenshot", Summary: "Screenshot the page", Description: "Captures the current state of the page without navigating.", Tags: cap, Request: browser.ScreenshotOptions{}, RequestOptional: true, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "The image.", Binary: true, BinaryTypes: []string{"image/png", "image/jpeg", "image/webp"}, Body: CaptureEnvelope{}}}}
	r.Handle("POST", P+"/screenshot", s.handlePageScreenshot, shot)
	shotGet := shot
	shotGet.ID = "pageScreenshotGet"
	shotGet.Summary = "Screenshot the page (query parameters)"
	shotGet.Request = nil
	shotGet.Params = []openapi.Param{{Name: "fullPage", Type: "boolean", Description: "Capture the whole page."}, {Name: "format", Enum: []string{"png", "jpeg", "webp"}, Description: "Image format."}, {Name: "quality", Type: "integer", Description: "Quality."}, {Name: "selector", Description: "Element to capture."}, {Name: "encoding", Enum: []string{"binary", "base64", "json"}, Description: "Response encoding."}}
	r.Handle("GET", P+"/screenshot", s.handlePageScreenshot, shotGet)
	pdf := openapi.Op{ID: "pagePdf", Summary: "Print the page to PDF", Tags: cap, Request: browser.PDFOptions{}, RequestOptional: true, Heavy: true, Upstream: true, Responses: []openapi.Resp{{Status: 200, Description: "The PDF.", Binary: true, BinaryTypes: []string{"application/pdf"}, Body: CaptureEnvelope{}}}}
	r.Handle("POST", P+"/pdf", s.handlePagePDF, pdf)
	pdfGet := pdf
	pdfGet.ID = "pagePdfGet"
	pdfGet.Summary = "Print the page to PDF (query parameters)"
	pdfGet.Request = nil
	pdfGet.Upstream = false // its parameters name no header or footer template to fetch
	pdfGet.Params = []openapi.Param{{Name: "format", Description: "Paper format."}, {Name: "landscape", Type: "boolean", Description: "Landscape."}, {Name: "encoding", Enum: []string{"binary", "base64", "json"}, Description: "Response encoding."}}
	r.Handle("GET", P+"/pdf", s.handlePagePDF, pdfGet)
	r.Handle("GET", P+"/mhtml", s.handlePageMHTML, openapi.Op{ID: "pageMhtml", Summary: "Archive the page as MHTML", Tags: cap, Heavy: true, Params: []openapi.Param{{Name: "encoding", Enum: []string{"binary", "base64", "json"}, Description: "Response encoding."}}, Responses: []openapi.Resp{{Status: 200, Description: "The archive.", Binary: true, BinaryTypes: []string{"multipart/related"}, Body: CaptureEnvelope{}}}})
	r.Handle("GET", P+"/content", s.handlePageContent, openapi.Op{ID: "getContent", Summary: "Get the HTML", Tags: cap, Params: []openapi.Param{{Name: "selector", Description: "Limit to this element."}}, Responses: []openapi.Resp{{Status: 200, Description: "HTML.", Body: PageContentResponse{}}}})
	r.Handle("GET", P+"/text", s.handlePageText, openapi.Op{ID: "getText", Summary: "Get the visible text", Tags: cap, Params: []openapi.Param{{Name: "selector", Description: "Limit to this element."}, {Name: "textContent", Type: "boolean", Description: "Use textContent."}}, Responses: []openapi.Resp{{Status: 200, Description: "Text.", Body: PageContentResponse{}}}})
	r.Handle("PUT", P+"/content", s.handleSetContent, openapi.Op{ID: "setContent", Summary: "Replace the document HTML", Tags: cap, Request: SetContentRequest{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Replaced.", Body: OKResult{}}}})
}

func (s *Server) handlePageScreenshot(c *Ctx) error {
	var o browser.ScreenshotOptions
	if err := c.BindAny(&o, true); err != nil {
		return err
	}
	pg, err := c.page()
	if err != nil {
		return err
	}
	cap, err := pg.Screenshot(c.R.Context(), o)
	if err != nil {
		return err
	}
	s.mOps.Inc("screenshot")
	return c.Capture(cap, o.Encoding, nil, "screenshot")
}

func (s *Server) handlePagePDF(c *Ctx) error {
	var o browser.PDFOptions
	if err := c.BindAny(&o, true); err != nil {
		return err
	}
	pg, err := c.page()
	if err != nil {
		return err
	}
	if o.Streamable() && c.wantsBytes(o.Encoding, "application/pdf") {
		st, err := pg.PDFStream(c.R.Context(), o)
		if err != nil {
			return err
		}
		defer func() { _ = st.Close() }()
		s.mOps.Inc("pdf")
		return c.CaptureStream(st.Meta, st, nil, "document")
	}
	cap, err := pg.PDF(c.R.Context(), o)
	if err != nil {
		return err
	}
	s.mOps.Inc("pdf")
	return c.Capture(cap, o.Encoding, nil, "document")
}

func (s *Server) handlePageMHTML(c *Ctx) error {
	pg, err := c.page()
	if err != nil {
		return err
	}
	cap, err := pg.MHTML(c.R.Context())
	if err != nil {
		return err
	}
	return c.Capture(cap, "", nil, "archive")
}

func (s *Server) handlePageContent(c *Ctx) error {
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		html, err := pg.Content(ctx, browser.ElementRef{Selector: c.Query("selector"), FrameRef: queryFrame(c)})
		if err != nil {
			return nil, err
		}
		return PageContentResponse{Content: html, Length: len(html), URL: pg.CurrentURL()}, nil
	})
}

func (s *Server) handlePageText(c *Ctx) error {
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		tc, _ := c.QueryBool("textContent", false)
		text, err := pg.Text(ctx, browser.ElementRef{Selector: c.Query("selector"), FrameRef: queryFrame(c)}, tc)
		if err != nil {
			return nil, err
		}
		return PageContentResponse{Content: text, Length: len(text), URL: pg.CurrentURL()}, nil
	})
}

func (s *Server) handleSetContent(c *Ctx) error {
	var o SetContentRequest
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	if l := s.limits().MaxHTMLLength; l > 0 && len(o.HTML) > l {
		return BadRequest("html exceeds %d bytes", l)
	}
	if len(o.TemplateData) > 0 && !bytes.Equal(bytes.TrimSpace(o.TemplateData), []byte("null")) {
		rendered, err := htmltemplate.Render(o.HTML, o.TemplateData, htmltemplate.Options{Strict: o.TemplateStrict, MaxOutput: int(s.cfg.Server.MaxBodyBytes)})
		if err != nil {
			return BadRequest("%v", err)
		}
		o.HTML = rendered
	}
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		return OKResult{OK: true}, pg.SetDocumentContent(ctx, o.HTML)
	})
}
