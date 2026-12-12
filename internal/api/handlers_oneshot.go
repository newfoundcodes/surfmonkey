package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image/color"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/browser"
	"github.com/newfoundcodes/surfmonkey/internal/imagediff"
	"github.com/newfoundcodes/surfmonkey/internal/openapi"
	"github.com/newfoundcodes/surfmonkey/internal/pdfx"
)

// ScreenshotRequest captures an image of a URL or HTML.
type ScreenshotRequest struct {
	RenderRequest
	browser.ScreenshotOptions
}

// PDFRequest prints a URL or HTML to PDF.
type PDFRequest struct {
	RenderRequest
	browser.PDFOptions
}

// RecordRequest records a short video of a page.
type RecordRequest struct {
	RenderRequest
	browser.RecordingOptions
	Encoding string `json:"encoding,omitempty" doc:"How the video is returned." enum:"binary,base64,json"`
}

// ContentRequest fetches rendered HTML or text.
type ContentRequest struct {
	RenderRequest
	Selector    string `json:"selector,omitempty" doc:"Return only this element (CSS, text=, role=, … chained with >>)."`
	TextContent bool   `json:"textContent,omitempty" doc:"For text: use textContent instead of innerText."`
	browser.FrameRef
}

// ContentResponse carries HTML or text.
type ContentResponse struct {
	Content string      `json:"content" doc:"Rendered HTML or text."`
	Length  int         `json:"length" doc:"Length in bytes."`
	Meta    OneShotMeta `json:"meta" doc:"Request metadata."`
}

// EvaluateRequest runs JavaScript on a page.
type EvaluateRequest struct {
	RenderRequest
	browser.EvaluateOptions
}

// EvaluateResponse carries a script result.
type EvaluateResponse struct {
	browser.EvaluateResult
	Meta OneShotMeta `json:"meta" doc:"Request metadata."`
}

// ExtractRequest scrapes structured data.
type ExtractRequest struct {
	RenderRequest
	browser.ExtractSpec
}

// QueryRequest queries elements.
type QueryRequest struct {
	RenderRequest
	browser.ElementQuery
}

// JSONResponse wraps an arbitrary JSON result with metadata.
type JSONResponse struct {
	Data json.RawMessage `json:"data" doc:"Operation result."`
	Meta OneShotMeta     `json:"meta" doc:"Request metadata."`
}

// LinksRequest lists links.
type LinksRequest struct {
	RenderRequest
	Unique bool `json:"unique,omitempty" doc:"Deduplicate by href."`
	Limit  int  `json:"limit,omitempty" doc:"Maximum links."`
}

// LimitRequest carries a limit.
type LimitRequest struct {
	RenderRequest
	Limit int `json:"limit,omitempty" doc:"Maximum items."`
}

// TablesRequest extracts tables.
type TablesRequest struct {
	RenderRequest
	Selector string `json:"selector,omitempty" doc:"Table selector (default table)."`
	Limit    int    `json:"limit,omitempty" doc:"Maximum tables."`
	MaxRows  int    `json:"maxRows,omitempty" doc:"Maximum rows per table."`
	browser.FrameRef
}

// FindRequest searches text.
type FindRequest struct {
	RenderRequest
	Text          string `json:"text" doc:"Text to find."`
	Selector      string `json:"selector,omitempty" doc:"Search inside this element."`
	CaseSensitive bool   `json:"caseSensitive,omitempty" doc:"Case sensitive search."`
	Limit         int    `json:"limit,omitempty" doc:"Maximum matches."`
	browser.FrameRef
}

// AccessibilityRequest fetches the accessibility tree.
type AccessibilityRequest struct {
	RenderRequest
	Depth           int  `json:"depth,omitempty" doc:"Maximum depth."`
	InterestingOnly bool `json:"interestingOnly,omitempty" doc:"Skip ignored and anonymous nodes."`
	Nested          bool `json:"nested,omitempty" doc:"Nested tree instead of a flat list."`
}

// HARRequest exports a HAR.
type HARRequest struct {
	RenderRequest
	IncludeBodies bool `json:"includeBodies,omitempty" doc:"Include response bodies (can be large)."`
}

// FetchRequest loads a URL and reports response metadata.
type FetchRequest struct {
	RenderRequest
	IncludeBody    bool `json:"includeBody,omitempty" doc:"Include the rendered HTML."`
	IncludeText    bool `json:"includeText,omitempty" doc:"Include the visible text."`
	IncludeCookies bool `json:"includeCookies,omitempty" doc:"Include cookies after the load."`
	IncludeConsole bool `json:"includeConsole,omitempty" doc:"Include console messages."`
	IncludeNetwork bool `json:"includeNetwork,omitempty" doc:"Include the network log."`
}

// FetchResponse is the result of a fetch.
type FetchResponse struct {
	Navigation *browser.NavigateResult `json:"navigation" doc:"Document response details."`
	Info       *browser.PageInfo       `json:"info,omitempty" doc:"Page summary."`
	Body       string                  `json:"body,omitempty" doc:"Rendered HTML."`
	Text       string                  `json:"text,omitempty" doc:"Visible text."`
	Cookies    []browser.Cookie        `json:"cookies,omitempty" doc:"Cookies."`
	Console    []browser.ConsoleEntry  `json:"console,omitempty" doc:"Console messages."`
	Network    []browser.NetworkEntry  `json:"network,omitempty" doc:"Network log."`
	Meta       OneShotMeta             `json:"meta" doc:"Request metadata."`
}

// ConsoleResponse lists console messages after a load.
type ConsoleResponse struct {
	Entries []browser.ConsoleEntry `json:"entries" doc:"Console messages and exceptions."`
	Meta    OneShotMeta            `json:"meta" doc:"Request metadata."`
}

// CookiesResponse lists cookies after a load.
type CookiesResponse struct {
	Cookies []browser.Cookie `json:"cookies" doc:"Cookies."`
	Meta    OneShotMeta      `json:"meta" doc:"Request metadata."`
}

// InfoResponse summarises a page after a load.
type InfoResponse struct {
	Info *browser.PageInfo `json:"info" doc:"Page summary."`
	Meta OneShotMeta       `json:"meta" doc:"Request metadata."`
}

// PerformanceResponse carries metrics after a load.
type PerformanceResponse struct {
	Performance *browser.PerformanceMetrics `json:"performance" doc:"Metrics."`
	Meta        OneShotMeta                 `json:"meta" doc:"Request metadata."`
}

// AccessibilityResponse carries the accessibility tree.
type AccessibilityResponse struct {
	Nodes []*browser.AXNode `json:"nodes" doc:"Accessibility nodes."`
	Meta  OneShotMeta       `json:"meta" doc:"Request metadata."`
}

// HARResponse carries a HAR document.
type HARResponse struct {
	HAR  *browser.HAR `json:"har" doc:"HTTP Archive 1.2 document."`
	Meta OneShotMeta  `json:"meta" doc:"Request metadata."`
}

// QueryResponse carries query results.
type QueryResponse struct {
	browser.QueryResult
	Meta OneShotMeta `json:"meta" doc:"Request metadata."`
}

// ExtractResponse carries scrape results.
type ExtractResponse struct {
	browser.ExtractResult
	Meta OneShotMeta `json:"meta" doc:"Request metadata."`
}

// CompareRequest compares two pages or images visually.
type CompareRequest struct {
	Before             *ScreenshotRequest `json:"before,omitempty" doc:"First page to capture."`
	After              *ScreenshotRequest `json:"after,omitempty" doc:"Second page to capture."`
	BeforeImage        string             `json:"beforeImage,omitempty" doc:"Base64 image used instead of capturing before."`
	AfterImage         string             `json:"afterImage,omitempty" doc:"Base64 image used instead of capturing after."`
	Threshold          float64            `json:"threshold,omitempty" doc:"Colour distance threshold 0-1 (default 0.1)." example:"0.1"`
	IgnoreAntialiasing bool               `json:"ignoreAntialiasing,omitempty" doc:"Ignore anti-aliasing differences."`
	IncludeDiffImage   bool               `json:"includeDiffImage,omitempty" doc:"Return the diff image (base64 PNG)."`
	IncludeImages      bool               `json:"includeImages,omitempty" doc:"Return both captured images (base64)."`
	DiffColor          *browser.RGBA      `json:"diffColor,omitempty" doc:"Colour used for differing pixels."`
	Timeout            browser.Millis     `json:"timeout,omitempty" doc:"Timeout in milliseconds for the whole comparison."`
}

// CompareResponse is the result of a visual comparison.
type CompareResponse struct {
	imagediff.Result
	DiffImage   string                  `json:"diffImage,omitempty" doc:"Base64 PNG highlighting differences."`
	BeforeImage string                  `json:"beforeImage,omitempty" doc:"Base64 first image."`
	AfterImage  string                  `json:"afterImage,omitempty" doc:"Base64 second image."`
	Before      *browser.NavigateResult `json:"before,omitempty" doc:"Navigation of the first capture."`
	After       *browser.NavigateResult `json:"after,omitempty" doc:"Navigation of the second capture."`
	DurationMs  int64                   `json:"durationMs" doc:"Total time."`
}

// RenderAllRequest performs several extractions in one request.
type RenderAllRequest struct {
	RenderRequest
	Include    []string                   `json:"include,omitempty" doc:"What to return: screenshot, pdf, html, text, metadata, links, images, seo, structuredData, cookies, console, network, performance, info, headings, forms, tables. Defaults to html, text, metadata, info." example:"[\"screenshot\",\"metadata\",\"text\"]"`
	Screenshot *browser.ScreenshotOptions `json:"screenshot,omitempty" doc:"Screenshot options when screenshot is included."`
	PDF        *browser.PDFOptions        `json:"pdf,omitempty" doc:"PDF options when pdf is included."`
}

// RenderAllResponse bundles several results.
type RenderAllResponse struct {
	Screenshot     *CaptureEnvelope            `json:"screenshot,omitempty" doc:"Screenshot."`
	PDF            *CaptureEnvelope            `json:"pdf,omitempty" doc:"PDF."`
	HTML           string                      `json:"html,omitempty" doc:"Rendered HTML."`
	Text           string                      `json:"text,omitempty" doc:"Visible text."`
	Metadata       json.RawMessage             `json:"metadata,omitempty" doc:"Document metadata."`
	Links          json.RawMessage             `json:"links,omitempty" doc:"Links."`
	Images         json.RawMessage             `json:"images,omitempty" doc:"Images."`
	SEO            json.RawMessage             `json:"seo,omitempty" doc:"SEO audit."`
	StructuredData json.RawMessage             `json:"structuredData,omitempty" doc:"Structured data."`
	Headings       json.RawMessage             `json:"headings,omitempty" doc:"Headings."`
	Forms          json.RawMessage             `json:"forms,omitempty" doc:"Forms."`
	Tables         json.RawMessage             `json:"tables,omitempty" doc:"Tables."`
	Cookies        []browser.Cookie            `json:"cookies,omitempty" doc:"Cookies."`
	Console        []browser.ConsoleEntry      `json:"console,omitempty" doc:"Console messages."`
	Network        []browser.NetworkEntry      `json:"network,omitempty" doc:"Network log."`
	Performance    *browser.PerformanceMetrics `json:"performance,omitempty" doc:"Performance metrics."`
	Info           *browser.PageInfo           `json:"info,omitempty" doc:"Page summary."`
	Meta           OneShotMeta                 `json:"meta" doc:"Request metadata."`
}

// AutomateRequest runs steps on a fresh page.
type AutomateRequest struct {
	RenderRequest
	Steps           []Step                     `json:"steps" doc:"Steps to execute in order."`
	StopOnError     *bool                      `json:"stopOnError,omitempty" doc:"Stop at the first failed step (default true). Steps marked optional never stop the run."`
	FinalScreenshot *browser.ScreenshotOptions `json:"finalScreenshot,omitempty" doc:"Capture a screenshot after the last step."`
}

// AutomateResponse is the result of a script.
type AutomateResponse struct {
	OK         bool                    `json:"ok" doc:"Every required step succeeded."`
	Steps      []StepResult            `json:"steps" doc:"Per step results."`
	Screenshot *CaptureEnvelope        `json:"screenshot,omitempty" doc:"Final screenshot."`
	Navigation *browser.NavigateResult `json:"navigation,omitempty" doc:"Initial navigation."`
	FinalURL   string                  `json:"finalUrl,omitempty" doc:"URL after the last step."`
	SessionID  string                  `json:"sessionId,omitempty" doc:"Session when kept."`
	PageID     string                  `json:"pageId,omitempty" doc:"Page when kept."`
	DurationMs int64                   `json:"durationMs" doc:"Total time."`
}

// BatchOperation is one operation of a batch.
type BatchOperation struct {
	ID      string          `json:"id,omitempty" doc:"Client identifier echoed in the result."`
	Type    string          `json:"type" doc:"Operation type: any one-shot endpoint name such as screenshot, pdf, content, text, metadata, links, seo, extract, evaluate, fetch, automate." example:"screenshot"`
	Request json.RawMessage `json:"request" doc:"Request body of that endpoint."`
}

// BatchRequest runs several one-shot operations.
type BatchRequest struct {
	Operations  []BatchOperation `json:"operations" doc:"Operations to execute."`
	Concurrency int              `json:"concurrency,omitempty" doc:"Operations executed in parallel (bounded by limits.maxConcurrentBatchOps)."`
	StopOnError bool             `json:"stopOnError,omitempty" doc:"Skip remaining operations after the first failure (sequential mode only)."`
}

// BatchResult is the result of one batch operation.
type BatchResult struct {
	ID         string          `json:"id,omitempty" doc:"Client identifier."`
	Index      int             `json:"index" doc:"Position of the operation in the request."`
	Type       string          `json:"type" doc:"Operation type."`
	OK         bool            `json:"ok" doc:"Operation succeeded."`
	Status     int             `json:"status" doc:"HTTP status the operation would have returned."`
	Result     json.RawMessage `json:"result,omitempty" doc:"Operation result (binary results use the JSON envelope)."`
	Error      *Problem        `json:"error,omitempty" doc:"Failure details."`
	DurationMs int64           `json:"durationMs" doc:"Operation time."`
	Skipped    bool            `json:"skipped,omitempty" doc:"Skipped after an earlier failure."`
}

// BatchResponse bundles batch results.
type BatchResponse struct {
	Results    []BatchResult `json:"results" doc:"Per operation results in request order."`
	Succeeded  int           `json:"succeeded" doc:"Successful operations."`
	Failed     int           `json:"failed" doc:"Failed operations."`
	DurationMs int64         `json:"durationMs" doc:"Total time."`
}

func (s *Server) registerOneShotRoutes(r *Router) {
	imageTypes := []string{"image/png", "image/jpeg", "image/webp"}
	curl := func(body string) []openapi.CodeSample {
		return []openapi.CodeSample{{Lang: "shell", Label: "curl", Source: body}}
	}
	shot := openapi.Op{ID: "screenshot", Cacheable: "screenshot", Summary: "Screenshot a URL or HTML", Description: "Opens the page in a fresh isolated context, applies emulation and actions, and returns an image. Supports full page, element and clipped captures in PNG, JPEG or WebP. Returns binary by default; use encoding=base64 or encoding=json for text responses.", Tags: []string{"Capture"}, Request: ScreenshotRequest{}, Heavy: true,
		RequestExample: map[string]any{"url": "https://example.com", "fullPage": true, "format": "jpeg", "quality": 85, "viewport": map[string]any{"width": 1440, "height": 900}, "waitUntil": "networkidle"},
		Responses:      []openapi.Resp{{Status: 200, Description: "The image.", Binary: true, BinaryTypes: imageTypes, Body: CaptureEnvelope{}, Headers: map[string]string{"X-Surfmonkey-Final-URL": "Final URL after redirects.", "X-Surfmonkey-Status": "HTTP status of the document.", "X-Surfmonkey-Width": "Image width.", "X-Surfmonkey-Height": "Image height."}}},
		CodeSamples: curl(`curl -X POST http://localhost:9876/api/v1/screenshot \
  -H 'Content-Type: application/json' \
  -d '{"url":"https://example.com","fullPage":true}' \
  -o example.png`)}
	r.Handle("POST", "/api/v1/screenshot", s.handleScreenshot, shot)
	shotGet := shot
	shotGet.ID = "screenshotGet"
	shotGet.Summary = "Screenshot a URL (query parameters)"
	shotGet.Description = "GET variant of the screenshot endpoint. Every field of the POST body can be given as a query parameter, using dots for nested objects (viewport.width=800). Handy for <img src> usage."
	shotGet.Request = nil
	shotGet.RequestExample = nil
	shotGet.Params = []openapi.Param{{Name: "url", Description: "Absolute URL to capture.", Required: true, Example: "https://example.com"}, {Name: "fullPage", Type: "boolean", Description: "Capture the whole page."}, {Name: "format", Enum: []string{"png", "jpeg", "webp"}, Description: "Image format."}, {Name: "quality", Type: "integer", Description: "JPEG/WebP quality."}, {Name: "viewport.width", Type: "integer", Description: "Viewport width."}, {Name: "viewport.height", Type: "integer", Description: "Viewport height."}, {Name: "device", Description: "Device preset name."}, {Name: "waitUntil", Description: "Navigation wait strategy."}, {Name: "selector", Description: "Capture only this element."}, {Name: "encoding", Enum: []string{"binary", "base64", "json"}, Description: "Response encoding."}}
	shotGet.CodeSamples = curl(`curl 'http://localhost:9876/api/v1/screenshot?url=https://example.com&fullPage=true&format=webp' -o example.webp`)
	r.Handle("GET", "/api/v1/screenshot", s.handleScreenshot, shotGet)

	pdf := openapi.Op{ID: "pdf", Cacheable: "pdf", Summary: "Print a URL or HTML to PDF", Description: "Renders the page and prints it with Chromium's PDF engine. Supports paper formats, margins, headers/footers with page numbers, page ranges, CSS page sizes, tagged PDFs and outlines.", Tags: []string{"Capture"}, Request: PDFRequest{}, Heavy: true,
		RequestExample: map[string]any{"url": "https://example.com", "format": "A4", "margin": "15mm", "printBackground": true, "footerTemplate": "<div style='font-size:8px;text-align:center;width:100%'><span class='pageNumber'></span>/<span class='totalPages'></span></div>"},
		Responses:      []openapi.Resp{{Status: 200, Description: "The PDF.", Binary: true, BinaryTypes: []string{"application/pdf"}, Body: CaptureEnvelope{}}},
		CodeSamples:    curl(`curl -X POST http://localhost:9876/api/v1/pdf -H 'Content-Type: application/json' -d '{"url":"https://example.com","format":"A4"}' -o example.pdf`)}
	r.Handle("POST", "/api/v1/pdf", s.handlePDF, pdf)
	pdfGet := pdf
	pdfGet.ID = "pdfGet"
	pdfGet.Summary = "Print a URL to PDF (query parameters)"
	pdfGet.Request = nil
	pdfGet.RequestExample = nil
	pdfGet.Params = []openapi.Param{{Name: "url", Description: "Absolute URL to print.", Required: true}, {Name: "format", Description: "Paper format."}, {Name: "landscape", Type: "boolean", Description: "Landscape orientation."}, {Name: "margin", Description: "Margin with unit."}, {Name: "encoding", Enum: []string{"binary", "base64", "json"}, Description: "Response encoding."}}
	pdfGet.CodeSamples = curl(`curl 'http://localhost:9876/api/v1/pdf?url=https://example.com&format=Letter' -o example.pdf`)
	r.Handle("GET", "/api/v1/pdf", s.handlePDF, pdfGet)

	r.Handle("POST", "/api/v1/pdf/merge", s.handlePDFMerge, openapi.Op{ID: "pdfMerge", Summary: "Print several documents into one PDF", Description: "Renders each entry of `documents` (a URL or HTML with its own print options, or an existing PDF given as base64) and concatenates the results in order. `metadata` is written into the merged document.", Tags: []string{"Capture"}, Request: PDFMergeRequest{}, Heavy: true,
		RequestExample: map[string]any{"documents": []map[string]any{{"url": "https://example.com", "format": "A4"}, {"html": "<h1>Appendix</h1>", "format": "A4", "landscape": true}}, "metadata": map[string]any{"title": "Report with appendix", "author": "Jane"}},
		Responses:      []openapi.Resp{{Status: 200, Description: "The merged PDF.", Binary: true, BinaryTypes: []string{"application/pdf"}, Body: CaptureEnvelope{}}},
		CodeSamples:    curl(`curl -X POST http://localhost:9876/api/v1/pdf/merge -H 'Content-Type: application/json' -d '{"documents":[{"url":"https://example.com"},{"url":"https://example.org"}]}' -o merged.pdf`)})
	r.Handle("POST", "/api/v1/pdf/info", s.handlePDFInfo, openapi.Op{ID: "pdfInfo", Summary: "Describe a PDF", Description: "Returns the page count, page sizes, version and document information of a PDF posted as base64 JSON or as a raw application/pdf body.", Tags: []string{"Capture"}, Request: PDFInfoRequest{}, Responses: []openapi.Resp{{Status: 200, Description: "Document information.", Body: pdfx.Info{}}}})
	r.Handle("POST", "/api/v1/mhtml", s.handleMHTML, openapi.Op{ID: "mhtml", Cacheable: "mhtml", Summary: "Archive a URL as MHTML", Description: "Captures the fully rendered page including sub-resources as a single MHTML file.", Tags: []string{"Capture"}, Request: RenderRequest{}, Heavy: true, RequestExample: map[string]any{"url": "https://example.com"}, Responses: []openapi.Resp{{Status: 200, Description: "The archive.", Binary: true, BinaryTypes: []string{"multipart/related"}, Body: CaptureEnvelope{}}}})
	r.Handle("POST", "/api/v1/record", s.handleRecord, openapi.Op{ID: "record", Summary: "Record a video of a page", Description: "Loads the page and records the viewport for durationMs milliseconds. The video is MP4 or WebM, whichever the browser writes (see the Content-Type). Requires a Chromium build with screen recording support.", Tags: []string{"Capture"}, Request: RecordRequest{}, Heavy: true, RequestExample: map[string]any{"url": "https://example.com", "durationMs": 2000}, Responses: []openapi.Resp{{Status: 200, Description: "The video.", Binary: true, BinaryTypes: []string{"video/mp4", "video/webm"}, Body: CaptureEnvelope{}}, {Status: 501, Description: "Recording unsupported by the browser.", Body: Problem{}}}})

	r.Handle("POST", "/api/v1/content", s.handleContent, openapi.Op{ID: "content", Cacheable: "content", Summary: "Get rendered HTML", Description: "Returns the DOM serialized after JavaScript ran, optionally limited to one element.", Tags: []string{"Extract"}, Request: ContentRequest{}, Heavy: true, RequestExample: map[string]any{"url": "https://example.com", "waitUntil": "networkidle"}, Responses: []openapi.Resp{{Status: 200, Description: "Rendered HTML.", Body: ContentResponse{}}}})
	contentGet := openapi.Op{ID: "contentGet", Cacheable: "content", Summary: "Get rendered HTML (query parameters)", Tags: []string{"Extract"}, Heavy: true, Params: []openapi.Param{{Name: "url", Required: true, Description: "Absolute URL."}, {Name: "selector", Description: "Limit to this element."}, {Name: "waitUntil", Description: "Navigation wait strategy."}}, Responses: []openapi.Resp{{Status: 200, Description: "Rendered HTML.", Body: ContentResponse{}}}}
	r.Handle("GET", "/api/v1/content", s.handleContent, contentGet)
	r.Handle("POST", "/api/v1/text", s.handleText, openapi.Op{ID: "text", Cacheable: "text", Summary: "Get visible text", Description: "Returns the visible text of the page or an element with whitespace collapsed.", Tags: []string{"Extract"}, Request: ContentRequest{}, Heavy: true, RequestExample: map[string]any{"url": "https://example.com", "selector": "h1"}, Responses: []openapi.Resp{{Status: 200, Description: "Visible text.", Body: ContentResponse{}}}})
	r.Handle("GET", "/api/v1/text", s.handleText, openapi.Op{ID: "textGet", Cacheable: "text", Summary: "Get visible text (query parameters)", Tags: []string{"Extract"}, Heavy: true, Params: []openapi.Param{{Name: "url", Required: true, Description: "Absolute URL."}, {Name: "selector", Description: "Limit to this element."}}, Responses: []openapi.Resp{{Status: 200, Description: "Visible text.", Body: ContentResponse{}}}})
	r.Handle("POST", "/api/v1/evaluate", s.handleEvaluate, openapi.Op{ID: "evaluate", Summary: "Evaluate JavaScript on a page", Description: "Loads the page and evaluates an expression, function or statements. Promises are awaited and the JSON serializable result is returned. Disabled when security.disableEvaluate is set.", Tags: []string{"Extract"}, Request: EvaluateRequest{}, Heavy: true, RequestExample: map[string]any{"url": "https://example.com", "expression": "({title: document.title, links: document.links.length})"}, Responses: []openapi.Resp{{Status: 200, Description: "Script result.", Body: EvaluateResponse{}}}})
	r.Handle("POST", "/api/v1/extract", s.handleExtract, openapi.Op{ID: "extract", Cacheable: "extract", Summary: "Scrape structured records", Description: "Declarative scraping: a root selector identifies repeated items and fields read text or attributes relative to each item.", Tags: []string{"Extract"}, Request: ExtractRequest{}, Heavy: true, RequestExample: map[string]any{"url": "https://news.ycombinator.com", "root": ".athing", "fields": []map[string]any{{"name": "title", "selector": ".titleline a"}, {"name": "url", "selector": ".titleline a", "attribute": "href"}}}, Responses: []openapi.Resp{{Status: 200, Description: "Extracted records.", Body: ExtractResponse{}}}})
	r.Handle("POST", "/api/v1/query", s.handleQuery, openapi.Op{ID: "query", Cacheable: "query", Summary: "Query elements", Description: "Returns serialized elements (tag, attributes, text, box, visibility, selector, XPath) matching a CSS selector or XPath.", Tags: []string{"Extract"}, Request: QueryRequest{}, Heavy: true, RequestExample: map[string]any{"url": "https://example.com", "selector": "a", "limit": 20}, Responses: []openapi.Resp{{Status: 200, Description: "Elements.", Body: QueryResponse{}}}})
	r.Handle("POST", "/api/v1/links", s.handleLinks, openapi.Op{ID: "links", Cacheable: "links", Summary: "List links", Tags: []string{"Extract"}, Request: LinksRequest{}, Heavy: true, RequestExample: map[string]any{"url": "https://example.com", "unique": true}, Responses: []openapi.Resp{{Status: 200, Description: "Links with text, rel, target and internal/external classification.", Body: JSONResponse{}}}})
	r.Handle("POST", "/api/v1/images", s.handleImages, openapi.Op{ID: "images", Cacheable: "images", Summary: "List images", Tags: []string{"Extract"}, Request: LimitRequest{}, Heavy: true, RequestExample: map[string]any{"url": "https://example.com", "limit": 20}, Responses: []openapi.Resp{{Status: 200, Description: "Images with natural and displayed sizes.", Body: JSONResponse{}}}})
	r.Handle("POST", "/api/v1/metadata", s.handleMetadata, openapi.Op{ID: "metadata", Cacheable: "metadata", Summary: "Get document metadata", Description: "Title, description, canonical, robots, meta tags, Open Graph, Twitter cards, icons, alternates, feeds, headings and JSON-LD.", Tags: []string{"Extract"}, Request: RenderRequest{}, Heavy: true, RequestExample: map[string]any{"url": "https://example.com"}, Responses: []openapi.Resp{{Status: 200, Description: "Metadata.", Body: JSONResponse{}}}})
	r.Handle("GET", "/api/v1/metadata", s.handleMetadata, openapi.Op{ID: "metadataGet", Cacheable: "metadata", Summary: "Get document metadata (query parameters)", Tags: []string{"Extract"}, Heavy: true, Params: []openapi.Param{{Name: "url", Required: true, Description: "Absolute URL."}}, Responses: []openapi.Resp{{Status: 200, Description: "Metadata.", Body: JSONResponse{}}}})
	r.Handle("POST", "/api/v1/tables", s.handleTables, openapi.Op{ID: "tables", Cacheable: "tables", Summary: "Extract tables", Tags: []string{"Extract"}, Request: TablesRequest{}, Heavy: true, RequestExample: map[string]any{"url": "https://example.com", "limit": 5}, Responses: []openapi.Resp{{Status: 200, Description: "Tables as rows and records.", Body: JSONResponse{}}}})
	r.Handle("POST", "/api/v1/forms", s.handleForms, openapi.Op{ID: "forms", Cacheable: "forms", Summary: "Describe forms", Tags: []string{"Extract"}, Request: RenderRequest{}, Heavy: true, RequestExample: map[string]any{"url": "https://example.com"}, Responses: []openapi.Resp{{Status: 200, Description: "Forms and fields.", Body: JSONResponse{}}}})
	r.Handle("POST", "/api/v1/structured-data", s.handleStructured, openapi.Op{ID: "structuredData", Cacheable: "structured-data", Summary: "Extract structured data", Description: "JSON-LD blocks, microdata items and RDFa.", Tags: []string{"Extract"}, Request: RenderRequest{}, Heavy: true, RequestExample: map[string]any{"url": "https://example.com"}, Responses: []openapi.Resp{{Status: 200, Description: "Structured data.", Body: JSONResponse{}}}})
	r.Handle("POST", "/api/v1/seo", s.handleSEO, openapi.Op{ID: "seo", Cacheable: "seo", Summary: "Run an SEO audit", Description: "Checks title, description, headings, canonical, viewport, alt texts, link text, structured data and more, returning a score and issues.", Tags: []string{"Extract"}, Request: RenderRequest{}, Heavy: true, RequestExample: map[string]any{"url": "https://example.com"}, Responses: []openapi.Resp{{Status: 200, Description: "Audit.", Body: JSONResponse{}}}})
	r.Handle("POST", "/api/v1/headings", s.handleHeadings, openapi.Op{ID: "headings", Cacheable: "headings", Summary: "List headings", Tags: []string{"Extract"}, Request: RenderRequest{}, Heavy: true, RequestExample: map[string]any{"url": "https://example.com"}, Responses: []openapi.Resp{{Status: 200, Description: "Heading outline.", Body: JSONResponse{}}}})
	r.Handle("POST", "/api/v1/find", s.handleFind, openapi.Op{ID: "find", Cacheable: "find", Summary: "Find text", Description: "Searches the visible text and returns matches with context and selectors.", Tags: []string{"Extract"}, Request: FindRequest{}, Heavy: true, RequestExample: map[string]any{"url": "https://example.com", "text": "Example Domain"}, Responses: []openapi.Resp{{Status: 200, Description: "Matches.", Body: JSONResponse{}}}})
	r.Handle("POST", "/api/v1/info", s.handleInfo, openapi.Op{ID: "info", Cacheable: "info", Summary: "Get page summary", Tags: []string{"Extract"}, Request: RenderRequest{}, Heavy: true, RequestExample: map[string]any{"url": "https://example.com"}, Responses: []openapi.Resp{{Status: 200, Description: "Summary.", Body: InfoResponse{}}}})
	r.Handle("POST", "/api/v1/fetch", s.handleFetch, openapi.Op{ID: "fetch", Summary: "Fetch a URL through the browser", Description: "Loads the URL with a real browser and returns the document response (status, headers, redirects, TLS details, timing) plus optional body, text, cookies, console and network log. Supports POST bodies and custom headers on the document request.", Tags: []string{"Extract"}, Request: FetchRequest{}, Heavy: true, RequestExample: map[string]any{"url": "https://example.com", "includeBody": true, "method": "GET"}, Responses: []openapi.Resp{{Status: 200, Description: "Response details.", Body: FetchResponse{}}}})
	r.Handle("POST", "/api/v1/cookies", s.handleCookies, openapi.Op{ID: "cookiesOneShot", Summary: "Get cookies after loading a URL", Tags: []string{"Extract"}, Request: RenderRequest{}, Heavy: true, RequestExample: map[string]any{"url": "https://example.com"}, Responses: []openapi.Resp{{Status: 200, Description: "Cookies.", Body: CookiesResponse{}}}})
	r.Handle("POST", "/api/v1/render", s.handleRenderAll, openapi.Op{ID: "render", Summary: "Render once, extract many", Description: "Loads the page once and returns any combination of screenshot, PDF, HTML, text, metadata, links, images, SEO audit, structured data, headings, forms, tables, cookies, console, network, performance and info.", Tags: []string{"Extract"}, Request: RenderAllRequest{}, Heavy: true, RequestExample: map[string]any{"url": "https://example.com", "include": []string{"screenshot", "metadata", "text"}}, Responses: []openapi.Resp{{Status: 200, Description: "Bundle.", Body: RenderAllResponse{}}}})

	r.Handle("POST", "/api/v1/performance", s.handlePerformance, openapi.Op{ID: "performance", Summary: "Measure performance", Description: "Navigation timing, paint timing, resource counts and browser runtime metrics.", Tags: []string{"Analyze"}, Request: RenderRequest{}, Heavy: true, RequestExample: map[string]any{"url": "https://example.com"}, Responses: []openapi.Resp{{Status: 200, Description: "Metrics.", Body: PerformanceResponse{}}}})
	r.Handle("POST", "/api/v1/accessibility", s.handleAccessibility, openapi.Op{ID: "accessibility", Cacheable: "accessibility", Summary: "Get the accessibility tree", Tags: []string{"Analyze"}, Request: AccessibilityRequest{}, Heavy: true, RequestExample: map[string]any{"url": "https://example.com"}, Responses: []openapi.Resp{{Status: 200, Description: "Accessibility nodes.", Body: AccessibilityResponse{}}}})
	r.Handle("POST", "/api/v1/har", s.handleHAR, openapi.Op{ID: "har", Summary: "Export a HAR of the page load", Tags: []string{"Analyze"}, Request: HARRequest{}, Heavy: true, RequestExample: map[string]any{"url": "https://example.com"}, Responses: []openapi.Resp{{Status: 200, Description: "HAR 1.2 document.", Body: HARResponse{}}}})
	r.Handle("POST", "/api/v1/console", s.handleConsole, openapi.Op{ID: "consoleOneShot", Summary: "Collect console output of a page load", Tags: []string{"Analyze"}, Request: RenderRequest{}, Heavy: true, RequestExample: map[string]any{"url": "https://example.com"}, Responses: []openapi.Resp{{Status: 200, Description: "Console messages and exceptions.", Body: ConsoleResponse{}}}})
	r.Handle("POST", "/api/v1/compare", s.handleCompare, openapi.Op{ID: "compare", Summary: "Visual comparison", Description: "Captures two pages (or accepts two images) and compares them pixel by pixel, returning the difference percentage, bounding box and an optional diff image.", Tags: []string{"Analyze"}, Request: CompareRequest{}, Heavy: true, RequestExample: map[string]any{"before": map[string]any{"url": "https://example.com"}, "after": map[string]any{"url": "https://staging.example.com"}, "includeDiffImage": true}, Responses: []openapi.Resp{{Status: 200, Description: "Comparison.", Body: CompareResponse{}}}})

	r.Handle("POST", "/api/v1/automate", s.handleAutomate, openapi.Op{ID: "automate", Summary: "Run an automation script", Description: "Opens a page and executes steps (navigate, click, type, wait, evaluate, screenshot, extract, ...). See GET /api/v1/reference/actions for every step type and its parameters.", Tags: []string{"Automate"}, Request: AutomateRequest{}, Heavy: true, RequestExample: map[string]any{"url": "https://example.com/login", "steps": []map[string]any{{"type": "fill", "selector": "#username", "value": "demo"}, {"type": "fill", "selector": "#password", "value": "secret"}, {"type": "click", "selector": "button[type=submit]", "waitForNavigation": true}, {"type": "screenshot", "fullPage": true}}}, Responses: append([]openapi.Resp{{Status: 200, Description: "Script results.", Body: AutomateResponse{}}}, scriptFailures(AutomateResponse{})...)})
	r.Handle("POST", "/api/v1/batch", s.handleBatch, openapi.Op{ID: "batch", Idempotent: true, Summary: "Run several one-shot operations", Description: "Executes up to limits.maxBatchSize operations, optionally in parallel, and returns every result in one response. Binary results are returned as JSON envelopes. With stream=true (or Accept: application/x-ndjson) results are streamed as NDJSON lines in completion order — `{\"kind\":\"result\",\"result\":{...}}` per operation and a final `{\"kind\":\"summary\",...}` line — so long batches can be consumed incrementally.", Tags: []string{"Automate"}, Params: []openapi.Param{{Name: "stream", Type: "boolean", Description: "Stream results as NDJSON as they complete."}}, Request: BatchRequest{}, RequestExample: map[string]any{"operations": []map[string]any{{"id": "a", "type": "screenshot", "request": map[string]any{"url": "https://example.com"}}, {"id": "b", "type": "metadata", "request": map[string]any{"url": "https://example.org"}}}}, Responses: []openapi.Resp{{Status: 200, Description: "Batch results.", Body: BatchResponse{}, Also: []openapi.Alt{{ContentType: "application/x-ndjson", Description: "With stream=true or Accept: application/x-ndjson: one JSON result per line in completion order, then a summary line."}}}}})
}

func (s *Server) handleScreenshot(c *Ctx) error {
	var req ScreenshotRequest
	if err := c.BindAny(&req, false); err != nil {
		return err
	}
	start := time.Now()
	return s.withPage(c, &req.RenderRequest, func(rc *renderContext) error {
		cap, err := rc.page.Screenshot(rc.ctx, req.ScreenshotOptions)
		if err != nil {
			return err
		}
		s.mOps.Inc("screenshot")
		_ = start
		return c.Capture(cap, req.Encoding, rc.navigation, filenameFor("screenshot", rc))
	})
}

func (s *Server) handlePDF(c *Ctx) error {
	var req PDFRequest
	if err := c.BindAny(&req, false); err != nil {
		return err
	}
	return s.withPage(c, &req.RenderRequest, func(rc *renderContext) error {
		if req.Streamable() && c.wantsBytes(req.Encoding, "application/pdf") {
			// The bytes, and nothing that needs the document as a whole: it goes to the client as the browser
			// delivers it, and the server holds a piece of it.
			st, err := rc.page.PDFStream(rc.ctx, req.PDFOptions)
			if err != nil {
				return err
			}
			defer func() { _ = st.Close() }()
			s.mOps.Inc("pdf")
			return c.CaptureStream(st.Meta, st, rc.navigation, filenameFor("document", rc))
		}
		cap, err := rc.page.PDF(rc.ctx, req.PDFOptions)
		if err != nil {
			return err
		}
		s.mOps.Inc("pdf")
		return c.Capture(cap, req.Encoding, rc.navigation, filenameFor("document", rc))
	})
}

// PDFMergeDocument is one input of a merge: a page to print or a PDF.
type PDFMergeDocument struct {
	RenderRequest
	browser.PDFOptions
	PDFBase64 string `json:"pdfBase64,omitempty" doc:"An existing PDF to include as is (base64) instead of printing a page."`
}

// PDFMergeRequest prints several documents into one PDF.
type PDFMergeRequest struct {
	Documents []PDFMergeDocument `json:"documents" doc:"Documents in output order (at most limits.maxActionsPerRequest)."`
	Metadata  *pdfx.Metadata     `json:"metadata,omitempty" doc:"Document information written into the merged PDF."`
	Encoding  string             `json:"encoding,omitempty" doc:"How the PDF is returned." enum:"binary,base64,json"`
	Info      bool               `json:"info,omitempty" doc:"Include the page count and document information in JSON responses."`
}

// PDFInfoRequest carries a PDF to describe.
type PDFInfoRequest struct {
	PDFBase64 string `json:"pdfBase64" doc:"The PDF, base64 encoded."`
}

func (s *Server) handlePDFMerge(c *Ctx) error {
	var req PDFMergeRequest
	if err := c.Bind(&req, false); err != nil {
		return err
	}
	if len(req.Documents) == 0 {
		return BadRequest("documents are required")
	}
	if max := s.limits().MaxActionsPerRequest; max > 0 && len(req.Documents) > max {
		return BadRequest("at most %d documents can be merged", max)
	}
	if req.Metadata != nil {
		if err := req.Metadata.Validate(); err != nil {
			return BadRequest("%v", err)
		}
	}
	start := time.Now()
	docs := make([][]byte, 0, len(req.Documents))
	var lastNav *browser.NavigateResult
	var printed int64 // what the browser printed, held in memory until the documents are merged
	for i := range req.Documents {
		d := &req.Documents[i]
		if d.PDFBase64 != "" {
			data, err := base64.StdEncoding.DecodeString(d.PDFBase64)
			if err != nil {
				return BadRequest("documents[%d].pdfBase64 is not valid base64", i)
			}
			if int64(len(data)) > s.cfg.Server.MaxBodyBytes {
				return BadRequest("documents[%d] exceeds the body limit", i)
			}
			docs = append(docs, data)
			continue
		}
		d.Encoding = ""
		var captured []byte
		err := s.withPage(c, &d.RenderRequest, func(rc *renderContext) error {
			cap, err := rc.page.PDF(rc.ctx, d.PDFOptions)
			if err != nil {
				return err
			}
			captured = cap.Data
			lastNav = rc.navigation
			return nil
		})
		if err != nil {
			var apiErr *APIError
			if errors.As(err, &apiErr) {
				apiErr.Message = fmt.Sprintf("documents[%d]: %s", i, apiErr.Message)
				return apiErr
			}
			return err
		}
		if printed += int64(len(captured)); s.limits().MaxResponseBodyBytes > 0 && printed > s.limits().MaxResponseBodyBytes {
			e := browser.NewError(browser.CodeCaptureTooLarge, "the documents that were printed are larger together than limits.maxResponseBodyBytes (%d bytes), and they are held in memory to be merged; merge fewer or smaller documents, or raise the limit", s.limits().MaxResponseBodyBytes)
			e.Details = map[string]any{"limit": s.limits().MaxResponseBodyBytes, "limitName": "limits.maxResponseBodyBytes", "document": i}
			return e
		}
		docs = append(docs, captured)
	}
	merged, err := pdfx.Merge(c.R.Context(), docs)
	if err != nil {
		return BadRequest("merge: %v", err)
	}
	if req.Metadata != nil && !req.Metadata.IsZero() {
		meta := *req.Metadata
		if meta.Producer == "" {
			meta.Producer = "Surfmonkey"
		}
		if merged, err = pdfx.SetMetadata(merged, meta); err != nil {
			return Errorf(http.StatusInternalServerError, "internal_error", "write metadata: %v", err)
		}
	}
	cap := &browser.Capture{Data: merged, ContentType: "application/pdf", Extension: "pdf", Size: len(merged), DurationMs: time.Since(start).Milliseconds()}
	if req.Info {
		if info, err := pdfx.Describe(c.R.Context(), merged); err == nil {
			cap.Info, cap.Pages = info, info.Pages
		}
	}
	s.mOps.Inc("pdf.merge")
	return c.Capture(cap, req.Encoding, lastNav, "merged")
}

func (s *Server) handlePDFInfo(c *Ctx) error {
	var data []byte
	if ct := c.R.Header.Get("Content-Type"); strings.HasPrefix(ct, "application/pdf") {
		body, err := io.ReadAll(io.LimitReader(c.R.Body, s.cfg.Server.MaxBodyBytes+1))
		if err != nil {
			return BadRequest("read body: %v", err)
		}
		if int64(len(body)) > s.cfg.Server.MaxBodyBytes {
			return BadRequest("body exceeds %d bytes", s.cfg.Server.MaxBodyBytes)
		}
		data = body
	} else {
		var req PDFInfoRequest
		if err := c.Bind(&req, false); err != nil {
			return err
		}
		if req.PDFBase64 == "" {
			return BadRequest("pdfBase64 is required (or post the PDF with Content-Type: application/pdf)")
		}
		var err error
		if data, err = base64.StdEncoding.DecodeString(req.PDFBase64); err != nil {
			return BadRequest("pdfBase64 is not valid base64")
		}
	}
	info, err := pdfx.Describe(c.R.Context(), data)
	if err != nil {
		return BadRequest("%v", err)
	}
	return c.OK(info)
}

func (s *Server) handleMHTML(c *Ctx) error {
	var req RenderRequest
	if err := c.Bind(&req, false); err != nil {
		return err
	}
	return s.withPage(c, &req, func(rc *renderContext) error {
		cap, err := rc.page.MHTML(rc.ctx)
		if err != nil {
			return err
		}
		s.mOps.Inc("mhtml")
		return c.Capture(cap, "", rc.navigation, filenameFor("archive", rc))
	})
}

func (s *Server) handleRecord(c *Ctx) error {
	var req RecordRequest
	if err := c.Bind(&req, false); err != nil {
		return err
	}
	return s.withPage(c, &req.RenderRequest, func(rc *renderContext) error {
		cap, err := rc.page.Record(rc.ctx, req.RecordingOptions)
		if err != nil {
			return err
		}
		s.mOps.Inc("record")
		return c.Capture(cap, req.Encoding, rc.navigation, filenameFor("recording", rc))
	})
}

func (s *Server) handleContent(c *Ctx) error {
	var req ContentRequest
	if err := c.BindAny(&req, false); err != nil {
		return err
	}
	start := time.Now()
	return s.withPage(c, &req.RenderRequest, func(rc *renderContext) error {
		html, err := rc.page.Content(rc.ctx, browser.ElementRef{Selector: req.Selector, FrameRef: req.FrameRef})
		if err != nil {
			return err
		}
		s.mOps.Inc("content")
		return c.OK(ContentResponse{Content: html, Length: len(html), Meta: rc.meta(start)})
	})
}

func (s *Server) handleText(c *Ctx) error {
	var req ContentRequest
	if err := c.BindAny(&req, false); err != nil {
		return err
	}
	start := time.Now()
	return s.withPage(c, &req.RenderRequest, func(rc *renderContext) error {
		text, err := rc.page.Text(rc.ctx, browser.ElementRef{Selector: req.Selector, FrameRef: req.FrameRef}, req.TextContent)
		if err != nil {
			return err
		}
		s.mOps.Inc("text")
		return c.OK(ContentResponse{Content: text, Length: len(text), Meta: rc.meta(start)})
	})
}

func (s *Server) handleEvaluate(c *Ctx) error {
	var req EvaluateRequest
	if err := c.Bind(&req, false); err != nil {
		return err
	}
	if err := s.prepareEvaluate(&req.EvaluateOptions); err != nil {
		return err
	}
	start := time.Now()
	return s.withPage(c, &req.RenderRequest, func(rc *renderContext) error {
		res, err := rc.page.Evaluate(rc.ctx, req.EvaluateOptions)
		if err != nil {
			return err
		}
		s.mOps.Inc("evaluate")
		return c.OK(EvaluateResponse{EvaluateResult: *res, Meta: rc.meta(start)})
	})
}

func (s *Server) handleExtract(c *Ctx) error {
	var req ExtractRequest
	if err := c.Bind(&req, false); err != nil {
		return err
	}
	start := time.Now()
	return s.withPage(c, &req.RenderRequest, func(rc *renderContext) error {
		res, err := rc.page.Extract(rc.ctx, req.ExtractSpec)
		if err != nil {
			return err
		}
		s.mOps.Inc("extract")
		return c.OK(ExtractResponse{ExtractResult: *res, Meta: rc.meta(start)})
	})
}

func (s *Server) handleQuery(c *Ctx) error {
	var req QueryRequest
	if err := c.Bind(&req, false); err != nil {
		return err
	}
	start := time.Now()
	return s.withPage(c, &req.RenderRequest, func(rc *renderContext) error {
		res, err := rc.page.Query(rc.ctx, req.ElementQuery)
		if err != nil {
			return err
		}
		s.mOps.Inc("query")
		return c.OK(QueryResponse{QueryResult: *res, Meta: rc.meta(start)})
	})
}

// jsonOneShot runs an extraction returning raw JSON.
func (s *Server) jsonOneShot(c *Ctx, req *RenderRequest, kind string, fn func(rc *renderContext) (json.RawMessage, error)) error {
	start := time.Now()
	return s.withPage(c, req, func(rc *renderContext) error {
		raw, err := fn(rc)
		if err != nil {
			return err
		}
		s.mOps.Inc(kind)
		return c.OK(JSONResponse{Data: raw, Meta: rc.meta(start)})
	})
}

func (s *Server) handleLinks(c *Ctx) error {
	var req LinksRequest
	if err := c.BindAny(&req, false); err != nil {
		return err
	}
	return s.jsonOneShot(c, &req.RenderRequest, "links", func(rc *renderContext) (json.RawMessage, error) { return rc.page.Links(rc.ctx, req.Unique, req.Limit) })
}

func (s *Server) handleImages(c *Ctx) error {
	var req LimitRequest
	if err := c.BindAny(&req, false); err != nil {
		return err
	}
	return s.jsonOneShot(c, &req.RenderRequest, "images", func(rc *renderContext) (json.RawMessage, error) { return rc.page.Images(rc.ctx, req.Limit) })
}

func (s *Server) handleMetadata(c *Ctx) error {
	var req RenderRequest
	if err := c.BindAny(&req, false); err != nil {
		return err
	}
	return s.jsonOneShot(c, &req, "metadata", func(rc *renderContext) (json.RawMessage, error) { return rc.page.Metadata(rc.ctx) })
}

func (s *Server) handleTables(c *Ctx) error {
	var req TablesRequest
	if err := c.BindAny(&req, false); err != nil {
		return err
	}
	return s.jsonOneShot(c, &req.RenderRequest, "tables", func(rc *renderContext) (json.RawMessage, error) {
		return rc.page.Tables(rc.ctx, browser.ElementRef{Selector: req.Selector, FrameRef: req.FrameRef}, req.Limit, req.MaxRows)
	})
}

func (s *Server) handleForms(c *Ctx) error {
	var req RenderRequest
	if err := c.BindAny(&req, false); err != nil {
		return err
	}
	return s.jsonOneShot(c, &req, "forms", func(rc *renderContext) (json.RawMessage, error) { return rc.page.Forms(rc.ctx) })
}

func (s *Server) handleStructured(c *Ctx) error {
	var req RenderRequest
	if err := c.BindAny(&req, false); err != nil {
		return err
	}
	return s.jsonOneShot(c, &req, "structuredData", func(rc *renderContext) (json.RawMessage, error) { return rc.page.StructuredData(rc.ctx) })
}

func (s *Server) handleSEO(c *Ctx) error {
	var req RenderRequest
	if err := c.BindAny(&req, false); err != nil {
		return err
	}
	return s.jsonOneShot(c, &req, "seo", func(rc *renderContext) (json.RawMessage, error) { return rc.page.SEOAudit(rc.ctx) })
}

func (s *Server) handleHeadings(c *Ctx) error {
	var req RenderRequest
	if err := c.BindAny(&req, false); err != nil {
		return err
	}
	return s.jsonOneShot(c, &req, "headings", func(rc *renderContext) (json.RawMessage, error) { return rc.page.Headings(rc.ctx) })
}

func (s *Server) handleFind(c *Ctx) error {
	var req FindRequest
	if err := c.Bind(&req, false); err != nil {
		return err
	}
	return s.jsonOneShot(c, &req.RenderRequest, "find", func(rc *renderContext) (json.RawMessage, error) {
		return rc.page.FindText(rc.ctx, req.Text, browser.ElementRef{Selector: req.Selector, FrameRef: req.FrameRef}, req.CaseSensitive, req.Limit)
	})
}

func (s *Server) handleInfo(c *Ctx) error {
	var req RenderRequest
	if err := c.BindAny(&req, false); err != nil {
		return err
	}
	start := time.Now()
	return s.withPage(c, &req, func(rc *renderContext) error {
		info, err := rc.page.Info(rc.ctx)
		if err != nil {
			return err
		}
		return c.OK(InfoResponse{Info: info, Meta: rc.meta(start)})
	})
}

func (s *Server) handleFetch(c *Ctx) error {
	var req FetchRequest
	if err := c.Bind(&req, false); err != nil {
		return err
	}
	start := time.Now()
	return s.withPage(c, &req.RenderRequest, func(rc *renderContext) error {
		resp := FetchResponse{Navigation: rc.navigation}
		if info, err := rc.page.Info(rc.ctx); err == nil {
			resp.Info = info
		}
		if req.IncludeBody {
			body, err := rc.page.Content(rc.ctx, browser.ElementRef{})
			if err != nil {
				return err
			}
			resp.Body = body
		}
		if req.IncludeText {
			text, err := rc.page.Text(rc.ctx, browser.ElementRef{}, false)
			if err != nil {
				return err
			}
			resp.Text = text
		}
		if req.IncludeCookies {
			cookies, err := rc.page.Cookies(rc.ctx, nil)
			if err != nil {
				return err
			}
			resp.Cookies = cookies
		}
		if req.IncludeConsole {
			resp.Console = rc.page.Console(0, 0)
		}
		if req.IncludeNetwork {
			resp.Network = rc.page.Network(browser.NetworkFilter{})
		}
		s.mOps.Inc("fetch")
		resp.Meta = rc.meta(start)
		return c.OK(resp)
	})
}

func (s *Server) handleCookies(c *Ctx) error {
	var req RenderRequest
	if err := c.Bind(&req, false); err != nil {
		return err
	}
	start := time.Now()
	return s.withPage(c, &req, func(rc *renderContext) error {
		cookies, err := rc.page.Cookies(rc.ctx, nil)
		if err != nil {
			return err
		}
		return c.OK(CookiesResponse{Cookies: cookies, Meta: rc.meta(start)})
	})
}

func (s *Server) handleConsole(c *Ctx) error {
	var req RenderRequest
	if err := c.Bind(&req, false); err != nil {
		return err
	}
	start := time.Now()
	return s.withPage(c, &req, func(rc *renderContext) error {
		return c.OK(ConsoleResponse{Entries: rc.page.Console(0, 0), Meta: rc.meta(start)})
	})
}

func (s *Server) handlePerformance(c *Ctx) error {
	var req RenderRequest
	if err := c.Bind(&req, false); err != nil {
		return err
	}
	start := time.Now()
	return s.withPage(c, &req, func(rc *renderContext) error {
		perf, err := rc.page.Performance(rc.ctx)
		if err != nil {
			return err
		}
		return c.OK(PerformanceResponse{Performance: perf, Meta: rc.meta(start)})
	})
}

func (s *Server) handleAccessibility(c *Ctx) error {
	var req AccessibilityRequest
	if err := c.Bind(&req, false); err != nil {
		return err
	}
	start := time.Now()
	return s.withPage(c, &req.RenderRequest, func(rc *renderContext) error {
		nodes, err := rc.page.AccessibilityTree(rc.ctx, req.Depth, req.InterestingOnly, req.Nested)
		if err != nil {
			return err
		}
		return c.OK(AccessibilityResponse{Nodes: nodes, Meta: rc.meta(start)})
	})
}

func (s *Server) handleHAR(c *Ctx) error {
	var req HARRequest
	if err := c.Bind(&req, false); err != nil {
		return err
	}
	start := time.Now()
	return s.withPage(c, &req.RenderRequest, func(rc *renderContext) error {
		har, err := rc.page.ExportHAR(rc.ctx, req.IncludeBodies, s.versionString())
		if err != nil {
			return err
		}
		return c.OK(HARResponse{HAR: har, Meta: rc.meta(start)})
	})
}

func (s *Server) handleRenderAll(c *Ctx) error {
	var req RenderAllRequest
	if err := c.Bind(&req, false); err != nil {
		return err
	}
	include := map[string]bool{}
	if len(req.Include) == 0 {
		req.Include = []string{"html", "text", "metadata", "info"}
	}
	for _, i := range req.Include {
		include[strings.ToLower(i)] = true
	}
	start := time.Now()
	return s.withPage(c, &req.RenderRequest, func(rc *renderContext) error {
		var resp RenderAllResponse
		p, ctx := rc.page, rc.ctx
		var err error
		if include["screenshot"] {
			opts := browser.ScreenshotOptions{}
			if req.Screenshot != nil {
				opts = *req.Screenshot
			}
			cap, e := p.Screenshot(ctx, opts)
			if e != nil {
				return e
			}
			resp.Screenshot = envelope(cap, nil)
		}
		if include["pdf"] {
			opts := browser.PDFOptions{}
			if req.PDF != nil {
				opts = *req.PDF
			}
			cap, e := p.PDF(ctx, opts)
			if e != nil {
				return e
			}
			resp.PDF = envelope(cap, nil)
		}
		if include["html"] || include["content"] {
			if resp.HTML, err = p.Content(ctx, browser.ElementRef{}); err != nil {
				return err
			}
		}
		if include["text"] {
			if resp.Text, err = p.Text(ctx, browser.ElementRef{}, false); err != nil {
				return err
			}
		}
		if include["metadata"] {
			if resp.Metadata, err = p.Metadata(ctx); err != nil {
				return err
			}
		}
		if include["links"] {
			if resp.Links, err = p.Links(ctx, true, 0); err != nil {
				return err
			}
		}
		if include["images"] {
			if resp.Images, err = p.Images(ctx, 0); err != nil {
				return err
			}
		}
		if include["seo"] {
			if resp.SEO, err = p.SEOAudit(ctx); err != nil {
				return err
			}
		}
		if include["structureddata"] || include["structured-data"] {
			if resp.StructuredData, err = p.StructuredData(ctx); err != nil {
				return err
			}
		}
		if include["headings"] {
			if resp.Headings, err = p.Headings(ctx); err != nil {
				return err
			}
		}
		if include["forms"] {
			if resp.Forms, err = p.Forms(ctx); err != nil {
				return err
			}
		}
		if include["tables"] {
			if resp.Tables, err = p.Tables(ctx, browser.ElementRef{}, 0, 0); err != nil {
				return err
			}
		}
		if include["cookies"] {
			if resp.Cookies, err = p.Cookies(ctx, nil); err != nil {
				return err
			}
		}
		if include["console"] {
			resp.Console = p.Console(0, 0)
		}
		if include["network"] {
			resp.Network = p.Network(browser.NetworkFilter{})
		}
		if include["performance"] {
			if resp.Performance, err = p.Performance(ctx); err != nil {
				return err
			}
		}
		if include["info"] {
			if resp.Info, err = p.Info(ctx); err != nil {
				return err
			}
		}
		s.mOps.Inc("render")
		resp.Meta = rc.meta(start)
		return c.OK(resp)
	})
}

func (s *Server) handleCompare(c *Ctx) error {
	var req CompareRequest
	if err := c.Bind(&req, false); err != nil {
		return err
	}
	if (req.Before == nil && req.BeforeImage == "") || (req.After == nil && req.AfterImage == "") {
		return BadRequest("before and after (page requests or images) are required")
	}
	start := time.Now()
	timeout, err := c.Timeout(req.Timeout)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(c.R.Context(), 2*timeout)
	defer cancel()
	capture := func(sr *ScreenshotRequest, img string) ([]byte, *browser.NavigateResult, error) {
		if img != "" {
			data, err := base64.StdEncoding.DecodeString(img)
			if err != nil {
				return nil, nil, BadRequest("image is not valid base64")
			}
			return data, nil, nil
		}
		var data []byte
		var nav *browser.NavigateResult
		if sr.Format == "" {
			sr.Format = "png"
		}
		cc := &Ctx{W: c.W, R: c.R.WithContext(ctx), Server: s, Start: c.Start, RequestID: c.RequestID}
		err := s.withPage(cc, &sr.RenderRequest, func(rc *renderContext) error {
			cap, err := rc.page.Screenshot(rc.ctx, sr.ScreenshotOptions)
			if err != nil {
				return err
			}
			data, nav = cap.Data, rc.navigation
			return nil
		})
		return data, nav, err
	}
	beforeData, beforeNav, err := capture(req.Before, req.BeforeImage)
	if err != nil {
		return err
	}
	afterData, afterNav, err := capture(req.After, req.AfterImage)
	if err != nil {
		return err
	}
	imgA, _, err := imagediff.Decode(beforeData)
	if err != nil {
		return BadRequest("before image cannot be decoded: %v", err)
	}
	imgB, _, err := imagediff.Decode(afterData)
	if err != nil {
		return BadRequest("after image cannot be decoded: %v", err)
	}
	opts := imagediff.Options{Threshold: req.Threshold, IgnoreAntialiasing: req.IgnoreAntialiasing, MaxPixels: s.limits().MaxImageDiffPixels}
	if req.DiffColor != nil {
		opts.DiffColor = color.RGBA{R: clampByte(req.DiffColor.R), G: clampByte(req.DiffColor.G), B: clampByte(req.DiffColor.B), A: 255}
	}
	res, diff, err := imagediff.Compare(imgA, imgB, opts)
	if err != nil {
		if errIs(err, imagediff.ErrTooLarge) {
			return Errorf(http.StatusRequestEntityTooLarge, "limit_exceeded", "images exceed %d pixels", s.limits().MaxImageDiffPixels)
		}
		return err
	}
	s.mOps.Inc("compare")
	resp := CompareResponse{Result: *res, Before: beforeNav, After: afterNav, DurationMs: time.Since(start).Milliseconds()}
	if req.IncludeDiffImage {
		resp.DiffImage = base64.StdEncoding.EncodeToString(diff)
	}
	if req.IncludeImages {
		resp.BeforeImage = base64.StdEncoding.EncodeToString(beforeData)
		resp.AfterImage = base64.StdEncoding.EncodeToString(afterData)
	}
	return c.OK(resp)
}

// scriptFailures documents what a script that fails in a step returns: the result of the script, with
// the error of that step, under the status of the error. A failure that comes before the script runs
// is a problem document, so both media types are listed.
func scriptFailures(result any) []openapi.Resp {
	statuses := []int{400, 403, 404, 409, 422, 500, 502, 504}
	out := make([]openapi.Resp, 0, len(statuses))
	for _, st := range statuses {
		out = append(out, openapi.Resp{
			Status:      st,
			Description: http.StatusText(st) + ". A step of the script failed: the body is the result of the script, with the error of that step. Any other failure came before the script ran and is a problem document.",
			Body:        result,
			Also:        []openapi.Alt{{ContentType: "application/problem+json", Body: Problem{}}},
		})
	}
	return out
}

func (s *Server) handleAutomate(c *Ctx) error {
	var req AutomateRequest
	if err := c.Bind(&req, false); err != nil {
		return err
	}
	if len(req.Steps) == 0 {
		return BadRequest("steps are required")
	}
	if len(req.Steps)+len(req.Actions) > s.limits().MaxActionsPerRequest {
		return BadRequest("at most %d steps are allowed", s.limits().MaxActionsPerRequest)
	}
	stop := req.StopOnError == nil || *req.StopOnError
	if !stop {
		for i := range req.Steps {
			req.Steps[i].Optional = true
		}
	}
	start := time.Now()
	return s.withPage(c, &req.RenderRequest, func(rc *renderContext) error {
		timeout, _ := c.Timeout(req.Timeout)
		results, runErr := s.runSteps(rc.ctx, rc.page, req.Steps, timeout)
		resp := AutomateResponse{OK: runErr == nil, Steps: results, Navigation: rc.navigation, FinalURL: rc.page.CurrentURL(), DurationMs: time.Since(start).Milliseconds()}
		if rc.kept {
			resp.SessionID, resp.PageID = rc.session.ID, rc.page.ID
		}
		if runErr == nil && req.FinalScreenshot != nil {
			cap, err := rc.page.Screenshot(rc.ctx, *req.FinalScreenshot)
			if err != nil {
				return err
			}
			resp.Screenshot = envelope(cap, nil)
		}
		s.mOps.Inc("automate")
		if runErr != nil {
			status := http.StatusUnprocessableEntity
			if ae, ok := runErr.(*APIError); ok && ae.Status >= 400 {
				status = ae.Status
			}
			if rc.ctx.Err() != nil {
				status = http.StatusGatewayTimeout
			}
			return c.JSON(status, resp)
		}
		return c.OK(resp)
	})
}

// batchHandlers maps batch operation types to one-shot handlers.
func (s *Server) batchHandlers() map[string]HandlerFunc {
	return map[string]HandlerFunc{
		"screenshot": s.handleScreenshot, "pdf": s.handlePDF, "mhtml": s.handleMHTML, "content": s.handleContent, "text": s.handleText,
		"evaluate": s.handleEvaluate, "extract": s.handleExtract, "query": s.handleQuery, "links": s.handleLinks, "images": s.handleImages,
		"metadata": s.handleMetadata, "tables": s.handleTables, "forms": s.handleForms, "structuredData": s.handleStructured, "seo": s.handleSEO,
		"headings": s.handleHeadings, "find": s.handleFind, "info": s.handleInfo, "fetch": s.handleFetch, "cookies": s.handleCookies,
		"render": s.handleRenderAll, "performance": s.handlePerformance, "accessibility": s.handleAccessibility, "har": s.handleHAR,
		"console": s.handleConsole, "automate": s.handleAutomate,
	}
}

func (s *Server) handleBatch(c *Ctx) error {
	var req BatchRequest
	if err := c.Bind(&req, false); err != nil {
		return err
	}
	if len(req.Operations) == 0 {
		return BadRequest("operations are required")
	}
	if len(req.Operations) > s.limits().MaxBatchSize {
		return BadRequest("at most %d operations per batch", s.limits().MaxBatchSize)
	}
	// A batch consumes one quota unit per operation, all or nothing.
	if err := s.takeQuota(c, int64(len(req.Operations))); err != nil {
		return err
	}
	handlers := s.batchHandlers()
	for i, op := range req.Operations {
		if _, ok := handlers[op.Type]; !ok {
			return BadRequest("operations[%d]: unknown type %q", i, op.Type)
		}
		if len(op.Request) == 0 {
			return BadRequest("operations[%d]: request is required", i)
		}
	}
	concurrency := req.Concurrency
	if concurrency <= 0 {
		concurrency = 1
	}
	if max := s.limits().MaxConcurrentBatchOps; max > 0 && concurrency > max {
		concurrency = max
	}
	start := time.Now()
	results := make([]BatchResult, len(req.Operations))
	// Streaming mode: each result is written as one NDJSON line as soon as
	// it is ready, followed by a summary line.
	stream := strings.EqualFold(c.Query("stream"), "true") || strings.Contains(c.R.Header.Get("Accept"), "application/x-ndjson")
	var streamMu sync.Mutex
	var flusher http.Flusher
	if stream {
		if f, ok := c.W.(http.Flusher); ok {
			flusher = f
		}
		h := c.W.Header()
		h.Set("Content-Type", "application/x-ndjson; charset=utf-8")
		h.Set("Cache-Control", "no-cache, no-transform")
		h.Set("X-Accel-Buffering", "no")
		c.W.WriteHeader(http.StatusOK)
	}
	emit := func(v any) {
		if !stream {
			return
		}
		line, err := json.Marshal(v)
		if err != nil {
			return
		}
		streamMu.Lock()
		s.armWrite(c.W)
		_, _ = c.W.Write(append(line, '\n'))
		if flusher != nil {
			flusher.Flush()
		}
		streamMu.Unlock()
	}
	run := func(i int) {
		op := req.Operations[i]
		opStart := time.Now()
		res := BatchResult{ID: op.ID, Type: op.Type}
		rec := newRecorder()
		sub := &Ctx{W: rec, R: c.R.Clone(c.R.Context()), Server: s, Start: opStart, RequestID: c.RequestID, Key: c.Key, Admin: c.Admin, Tenant: c.Tenant, Ident: c.Ident, op: "batch." + op.Type}
		sub.R.Method = http.MethodPost
		sub.R.Body = newBodyReader(op.Request)
		sub.R.ContentLength = int64(len(op.Request))
		sub.R.Header = c.R.Header.Clone()
		sub.R.Header.Set("Content-Type", "application/json")
		sub.R.URL.RawQuery = "encoding=json"
		release, err := s.acquireSlot(c.R.Context(), s.slotClient(c))
		if err != nil {
			p := toProblem(err, c.R.URL.Path, c.RequestID)
			res.Status, res.Error = p.Status, p
		} else {
			err = handlers[op.Type](sub)
			release()
			if err != nil {
				p := toProblem(err, c.R.URL.Path, c.RequestID)
				res.Status, res.Error = p.Status, p
			} else {
				res.Status = rec.status
				if rec.status == 0 {
					res.Status = http.StatusOK
				}
				body := rec.body.Bytes()
				if res.Status >= 400 {
					var p Problem
					if json.Unmarshal(body, &p) == nil {
						res.Error = &p
					}
				} else {
					res.OK = true
					if json.Valid(body) {
						res.Result = append(json.RawMessage{}, body...)
					} else {
						enc, _ := json.Marshal(map[string]any{"data": base64.StdEncoding.EncodeToString(body), "contentType": rec.Header().Get("Content-Type")})
						res.Result = enc
					}
				}
			}
		}
		res.DurationMs = time.Since(opStart).Milliseconds()
		res.Index = i
		results[i] = res
		emit(streamLine{Kind: "result", Result: &res})
	}
	if concurrency == 1 {
		failed := false
		for i := range req.Operations {
			if failed && req.StopOnError {
				results[i] = BatchResult{ID: req.Operations[i].ID, Type: req.Operations[i].Type, Skipped: true, Index: i}
				emit(streamLine{Kind: "result", Result: &results[i]})
				continue
			}
			run(i)
			if !results[i].OK {
				failed = true
			}
		}
	} else {
		var wg sync.WaitGroup
		sem := make(chan struct{}, concurrency)
		for i := range req.Operations {
			wg.Add(1)
			sem <- struct{}{}
			go func(i int) {
				defer wg.Done()
				defer func() { <-sem }()
				run(i)
			}(i)
		}
		wg.Wait()
	}
	resp := BatchResponse{Results: results, DurationMs: time.Since(start).Milliseconds()}
	for _, r := range results {
		if r.OK {
			resp.Succeeded++
		} else if !r.Skipped {
			resp.Failed++
		}
	}
	s.mOps.Inc("batch")
	if stream {
		emit(streamLine{Kind: "summary", Summary: &BatchSummary{Succeeded: resp.Succeeded, Failed: resp.Failed, Total: len(results), DurationMs: resp.DurationMs}})
		return nil
	}
	return c.OK(resp)
}

// streamLine is one NDJSON line of a streamed batch.
type streamLine struct {
	Kind    string        `json:"kind" doc:"result or summary." enum:"result,summary"`
	Result  *BatchResult  `json:"result,omitempty" doc:"One operation's outcome (kind=result)."`
	Summary *BatchSummary `json:"summary,omitempty" doc:"Totals (kind=summary, last line)."`
}

// BatchSummary closes a streamed batch.
type BatchSummary struct {
	Succeeded  int   `json:"succeeded" doc:"Successful operations."`
	Failed     int   `json:"failed" doc:"Failed operations."`
	Total      int   `json:"total" doc:"Operations in the batch."`
	DurationMs int64 `json:"durationMs" doc:"Total time."`
}

// jobRunners: one-shot handlers executed asynchronously.
func (s *Server) registerJobRunners() {
	handlers := s.batchHandlers()
	for typ, h := range handlers {
		s.jobs.Register(typ, func(ctx context.Context, job *jobsJob) (*jobsResult, error) {
			rec := newRecorder()
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/jobs/"+job.ID, newBodyReader(job.Request))
			if err != nil {
				return nil, err
			}
			req.Header.Set("Content-Type", "application/json")
			req.URL.RawQuery = "encoding=binary"
			c := &Ctx{W: rec, R: req, Server: s, Start: time.Now(), RequestID: job.ID, op: "job." + typ, timings: &timings{}}
			c.R = c.R.WithContext(withTimings(c.R.Context(), c.timings))
			// Jobs queue as one client so they cannot crowd out interactive
			// requests, and interactive requests cannot starve the workers.
			release, err := s.acquireSlot(ctx, "jobs")
			if err != nil {
				return nil, err
			}
			defer release()
			if err := h(c); err != nil {
				p := toProblem(err, "/api/v1/jobs/"+job.ID, job.ID)
				return nil, Errorf(p.Status, p.Code, "%s", p.Detail).WithDetails(p.Details)
			}
			if rec.status >= 400 {
				var p Problem
				if json.Unmarshal(rec.body.Bytes(), &p) == nil {
					return nil, Errorf(p.Status, p.Code, "%s", p.Detail).WithDetails(p.Details)
				}
				return nil, fmt.Errorf("operation failed with status %d", rec.status)
			}
			ct := rec.Header().Get("Content-Type")
			if strings.HasPrefix(ct, "application/json") {
				return &jobsResult{JSON: append(json.RawMessage{}, rec.body.Bytes()...)}, nil
			}
			ext := "bin"
			switch {
			case strings.Contains(ct, "png"):
				ext = "png"
			case strings.Contains(ct, "jpeg"):
				ext = "jpg"
			case strings.Contains(ct, "webp"):
				ext = "webp"
			case strings.Contains(ct, "pdf"):
				ext = "pdf"
			case strings.Contains(ct, "webm"):
				ext = "webm"
			case strings.Contains(ct, "mp4"):
				ext = "mp4"
			case strings.Contains(ct, "multipart/related"):
				ext = "mhtml"
			}
			return &jobsResult{Data: append([]byte{}, rec.body.Bytes()...), ContentType: ct, Extension: ext}, nil
		})
	}
}

// clampByte converts a colour channel to uint8, saturating out of range values.
func clampByte(v int) uint8 {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return uint8(v)
}
