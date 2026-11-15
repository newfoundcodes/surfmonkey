package browser

import (
	"embed"
	"encoding/json"
	"fmt"
	"strings"
)

//go:embed js/*.js
var jsFS embed.FS

// jsCommon is the shared helper prelude.
var jsCommon = mustJS("_common.js")

// Page function sources. Each is a JavaScript function expression that takes
// a single JSON argument.
var (
	jsQuery               = mustJS("query.js")
	jsExtract             = mustJS("extract.js")
	jsLinks               = mustJS("links.js")
	jsImages              = mustJS("images.js")
	jsMetadata            = mustJS("metadata.js")
	jsTables              = mustJS("tables.js")
	jsForms               = mustJS("forms.js")
	jsStructured          = mustJS("structured.js")
	jsSEO                 = mustJS("seo.js")
	jsPageInfo            = mustJS("pageinfo.js")
	jsTiming              = mustJS("timing.js")
	jsScrollToBottom      = mustJS("scroll_to_bottom.js")
	jsHide                = mustJS("hide.js")
	jsStorage             = mustJS("storage.js")
	jsSelect              = mustJS("select.js")
	jsFill                = mustJS("fill.js")
	jsFindText            = mustJS("find_text.js")
	jsElementRect         = mustJS("element_rect.js")
	jsDisableAnimations   = mustJS("disable_animations.js")
	jsText                = mustJS("text.js")
	jsInjectStyle         = mustJS("inject_style.js")
	jsNewDocumentStyle    = mustJS("new_document_style.js")
	jsLCPObserver         = mustJS("lcp_observer.js")
	jsScroll              = mustJS("scroll.js")
	jsHeadings            = mustJS("headings.js")
	jsFonts               = mustJS("fonts.js")
	jsWaitText            = mustJS("wait_text.js")
	jsElementAction       = mustJS("element_action.js")
	jsWaitState           = mustJS("wait_state.js")
	jsPoll                = mustJS("poll.js")
	jsResolveElement      = mustJS("resolve_element.js")
	jsFrameOffset         = mustJS("frame_offset.js")
	jsOuterHTML           = mustJS("outer_html.js")
	jsMask                = mustJS("mask.js")
	jsServiceWorkers      = mustJS("service_workers.js")
	jsClipboard           = mustJS("clipboard.js")
	jsBlockServiceWorkers = mustJS("block_service_workers.js")
)

func mustJS(name string) string {
	b, err := jsFS.ReadFile("js/" + name)
	if err != nil {
		panic(fmt.Sprintf("embedded script %s missing: %v", name, err))
	}
	return strings.TrimSpace(string(b))
}

// jsCall builds an expression that evaluates fn with args inside a private
// scope that has the shared helpers. The expression yields a promise so it
// must be evaluated with awaitPromise.
func jsCall(fn string, args any) (string, error) {
	var argJSON []byte
	if args == nil {
		argJSON = []byte("undefined")
	} else {
		var err error
		argJSON, err = json.Marshal(args)
		if err != nil {
			return "", fmt.Errorf("encode script arguments: %w", err)
		}
	}
	// JSON is not a strict subset of JavaScript: U+2028/U+2029 must be escaped.
	s := strings.NewReplacer(" ", ` `, " ", ` `).Replace(string(argJSON))
	return "(async () => {\n" + jsCommon + "\nreturn await (" + fn + ")(" + s + ");\n})()", nil
}

// jsNewDocumentStyleSource returns a script that injects css into every new document.
func jsNewDocumentStyleSource(css string) string {
	b, _ := json.Marshal(css)
	return "(" + jsNewDocumentStyle + ")(" + string(b) + ");"
}

// wrapUserExpression makes a user supplied expression or function body safe to
// evaluate and awaits promises.
func wrapUserExpression(expr string) string {
	e := strings.TrimSpace(expr)
	if e == "" {
		return "undefined"
	}
	// A bare function expression is called with no arguments.
	if looksLikeFunction(e) {
		return "(async () => { const __f = (" + e + "); return await __f(); })()"
	}
	return "(async () => { return await (" + e + "\n); })()"
}

func looksLikeFunction(e string) bool {
	if strings.HasPrefix(e, "function") || strings.HasPrefix(e, "async function") || strings.HasPrefix(e, "async (") || strings.HasPrefix(e, "async(") {
		return true
	}
	// Arrow function such as "() => ..." or "(a, b) => ...".
	if strings.HasPrefix(e, "(") {
		depth := 0
		for i, r := range e {
			switch r {
			case '(':
				depth++
			case ')':
				depth--
				if depth == 0 {
					rest := strings.TrimSpace(e[i+1:])
					return strings.HasPrefix(rest, "=>")
				}
			}
		}
	}
	return false
}
