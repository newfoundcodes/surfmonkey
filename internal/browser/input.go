package browser

import (
	"context"
	"encoding/base64"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/dom"
	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
)

// ClickOptions configure a click.
type ClickOptions struct {
	Selector string `json:"selector,omitempty" doc:"Selector of the element to click (CSS, text=, role=, … chained with >>)." example:"button[type=submit]"`
	FrameRef
	X                 float64  `json:"x,omitempty" doc:"Viewport X coordinate when no selector is given."`
	Y                 float64  `json:"y,omitempty" doc:"Viewport Y coordinate when no selector is given."`
	Button            string   `json:"button,omitempty" doc:"Mouse button." enum:"left,right,middle,back,forward"`
	ClickCount        int      `json:"clickCount,omitempty" doc:"Number of clicks (2 for double click)." example:"1"`
	Modifiers         []string `json:"modifiers,omitempty" doc:"Modifier keys held during the click (Alt, Control, Meta, Shift)."`
	WaitFor           string   `json:"waitFor,omitempty" doc:"Element state to wait for before clicking." enum:"attached,visible,enabled"`
	Timeout           Millis   `json:"timeout,omitempty" doc:"Timeout in milliseconds."`
	WaitForNavigation bool     `json:"waitForNavigation,omitempty" doc:"Wait for a navigation triggered by the click to finish."`
	WaitUntil         string   `json:"waitUntil,omitempty" doc:"Lifecycle event for waitForNavigation." enum:"load,domcontentloaded,networkidle,networkalmostidle,commit,none"`
}

// TypeOptions configure typing.
type TypeOptions struct {
	Selector string `json:"selector,omitempty" doc:"Selector of the element that receives the keys. The focused element when empty."`
	FrameRef
	Text    string `json:"text" doc:"Text to type. Use \\n for Enter." example:"hello world"`
	DelayMs int    `json:"delayMs,omitempty" doc:"Delay between key presses in milliseconds."`
	Clear   bool   `json:"clear,omitempty" doc:"Clear the field before typing."`
	Mode    string `json:"mode,omitempty" doc:"keys (default) dispatches key events per character; insert inserts the text at once like a paste or dictation (works for any script); ime goes through a composition session (compositionstart/update/end events) before committing, like an input method editor." enum:"keys,insert,ime"`
	Timeout Millis `json:"timeout,omitempty" doc:"Timeout in milliseconds."`
}

// FillOptions set a value directly.
type FillOptions struct {
	Selector string `json:"selector" doc:"Selector of the input, textarea, select or contenteditable element."`
	FrameRef
	Value   string `json:"value" doc:"Value to set. For checkboxes use true/false."`
	Timeout Millis `json:"timeout,omitempty" doc:"Timeout in milliseconds."`
}

// PressOptions press a key or shortcut.
type PressOptions struct {
	Key      string `json:"key" doc:"Key name or shortcut such as Enter, Escape, ArrowDown, Control+a, Shift+Tab." example:"Enter"`
	Selector string `json:"selector,omitempty" doc:"Focus this element first."`
	FrameRef
	Count   int    `json:"count,omitempty" doc:"Repeat the key press."`
	DelayMs int    `json:"delayMs,omitempty" doc:"Delay between presses."`
	Timeout Millis `json:"timeout,omitempty" doc:"Timeout in milliseconds."`
}

// SelectOptions choose options of a select element.
type SelectOptions struct {
	Selector string `json:"selector" doc:"Selector of the select element."`
	FrameRef
	Values  []string `json:"values,omitempty" doc:"Option values to select."`
	Labels  []string `json:"labels,omitempty" doc:"Option labels to select."`
	Indexes []int    `json:"indexes,omitempty" doc:"Option indexes to select."`
}

// ScrollOptions scroll the page or an element into view.
type ScrollOptions struct {
	Selector string `json:"selector,omitempty" doc:"Scroll this element into view."`
	FrameRef
	Block          string  `json:"block,omitempty" doc:"Vertical alignment for selector scrolls." enum:"start,center,end,nearest"`
	To             string  `json:"to,omitempty" doc:"Scroll to the top or bottom of the document." enum:"top,bottom"`
	X              float64 `json:"x,omitempty" doc:"Absolute horizontal scroll position."`
	Y              float64 `json:"y,omitempty" doc:"Absolute vertical scroll position."`
	DeltaX         float64 `json:"deltaX,omitempty" doc:"Relative horizontal scroll."`
	DeltaY         float64 `json:"deltaY,omitempty" doc:"Relative vertical scroll."`
	Wheel          bool    `json:"wheel,omitempty" doc:"Dispatch real mouse wheel events at (x, y) instead of calling scroll APIs."`
	ScrollToBottom bool    `json:"scrollToBottom,omitempty" doc:"Scroll through the whole page step by step (triggers lazy loading)."`
	StepDelayMs    int     `json:"stepDelayMs,omitempty" doc:"Delay between steps for scrollToBottom."`
}

// ScrollPosition is the scroll offset after a scroll.
type ScrollPosition struct {
	X float64 `json:"x" doc:"Horizontal offset."`
	Y float64 `json:"y" doc:"Vertical offset."`
}

// UploadFile is a file to put into a file input.
type UploadFile struct {
	Name          string `json:"name" doc:"File name." example:"photo.png"`
	ContentBase64 string `json:"contentBase64" doc:"Base64 encoded file content."`
	ContentType   string `json:"contentType,omitempty" doc:"MIME type (informational)."`
}

// maxPointerCoordinate is far outside any screen and any scroll distance. Chrome cannot hold a pointer event much
// beyond it: one release refuses the event and another never answers it.
const maxPointerCoordinate = 1e7

// checkPointer rejects coordinates and wheel deltas that no screen has, before the browser sees them.
func checkPointer(values ...float64) error {
	for _, v := range values {
		if math.IsNaN(v) || math.Abs(v) > maxPointerCoordinate {
			return NewError(CodeInvalidArgument, "coordinates and wheel deltas must be between -10000000 and 10000000")
		}
	}
	return nil
}

// UploadOptions set files on a file input.
type UploadOptions struct {
	Selector string `json:"selector" doc:"Selector of the input[type=file] element."`
	FrameRef
	Files []UploadFile `json:"files" doc:"Files to upload."`
}

// MouseOptions dispatch a raw mouse event.
type MouseOptions struct {
	Type       string   `json:"type" doc:"Event type." enum:"move,down,up,wheel,click,dblclick"`
	X          float64  `json:"x" doc:"Viewport X coordinate."`
	Y          float64  `json:"y" doc:"Viewport Y coordinate."`
	Button     string   `json:"button,omitempty" doc:"Mouse button." enum:"left,right,middle,none"`
	ClickCount int      `json:"clickCount,omitempty" doc:"Click count for down/up/click events."`
	DeltaX     float64  `json:"deltaX,omitempty" doc:"Horizontal wheel delta."`
	DeltaY     float64  `json:"deltaY,omitempty" doc:"Vertical wheel delta."`
	Modifiers  []string `json:"modifiers,omitempty" doc:"Modifier keys."`
	Steps      int      `json:"steps,omitempty" doc:"Intermediate move events for move (default 1)."`
}

// KeyboardOptions dispatch a raw keyboard event.
type KeyboardOptions struct {
	Type      string   `json:"type" doc:"Event type." enum:"down,up,press,insertText"`
	Key       string   `json:"key,omitempty" doc:"Key name (Enter, a, ArrowLeft, ...)."`
	Text      string   `json:"text,omitempty" doc:"Text for insertText."`
	Modifiers []string `json:"modifiers,omitempty" doc:"Modifier keys."`
}

// DragOptions drag an element or point onto another.
type DragOptions struct {
	FromSelector string `json:"fromSelector,omitempty" doc:"Element to drag."`
	FrameRef
	ToSelector string  `json:"toSelector,omitempty" doc:"Drop target element."`
	FromX      float64 `json:"fromX,omitempty" doc:"Start X when no selector."`
	FromY      float64 `json:"fromY,omitempty" doc:"Start Y when no selector."`
	ToX        float64 `json:"toX,omitempty" doc:"End X when no selector."`
	ToY        float64 `json:"toY,omitempty" doc:"End Y when no selector."`
	Steps      int     `json:"steps,omitempty" doc:"Intermediate mouse moves (default 10)."`
}

// TapOptions tap with touch emulation.
type TapOptions struct {
	Selector string `json:"selector,omitempty" doc:"Element to tap."`
	FrameRef
	X float64 `json:"x,omitempty" doc:"Viewport X when no selector."`
	Y float64 `json:"y,omitempty" doc:"Viewport Y when no selector."`
}

// ActionResult reports an input action outcome.
type ActionResult struct {
	OK         bool            `json:"ok" doc:"Action completed."`
	DurationMs int64           `json:"durationMs" doc:"Time taken."`
	URL        string          `json:"url,omitempty" doc:"URL after the action."`
	Navigation *NavigateResult `json:"navigation,omitempty" doc:"Navigation details when the action triggered one."`
	Value      any             `json:"value,omitempty" doc:"Action specific value (selected options, scroll position, ...)."`
}

func (p *Page) actionResult(start time.Time, value any) *ActionResult {
	return &ActionResult{OK: true, DurationMs: time.Since(start).Milliseconds(), URL: p.CurrentURL(), Value: value}
}

var modifierNames = map[string]kb.Modifier{
	"alt": kb.ModifierAlt, "option": kb.ModifierAlt,
	"control": kb.ModifierCtrl, "ctrl": kb.ModifierCtrl,
	"meta": kb.ModifierMeta, "command": kb.ModifierMeta, "cmd": kb.ModifierMeta, "super": kb.ModifierMeta, "win": kb.ModifierMeta,
	"shift": kb.ModifierShift,
}

func parseModifiers(names []string) ([]kb.Modifier, error) {
	out := make([]kb.Modifier, 0, len(names))
	for _, n := range names {
		m, ok := modifierNames[strings.ToLower(strings.TrimSpace(n))]
		if !ok {
			return nil, NewError(CodeInvalidArgument, "unknown modifier %q", n)
		}
		out = append(out, m)
	}
	return out, nil
}

func modifierMask(mods []kb.Modifier) int64 {
	var m int64
	for _, x := range mods {
		m |= int64(x)
	}
	return m
}

var keyByName = func() map[string]rune {
	m := map[string]rune{}
	for r, k := range kb.Keys {
		if k.Code != "" {
			if _, exists := m[strings.ToLower(k.Code)]; !exists || !k.Shift {
				m[strings.ToLower(k.Code)] = r
			}
		}
		if k.Key != "" {
			if _, exists := m[strings.ToLower(k.Key)]; !exists || !k.Shift {
				m[strings.ToLower(k.Key)] = r
			}
		}
	}
	m["enter"], m["return"], m["tab"], m["escape"], m["esc"], m["backspace"], m["space"], m["spacebar"] = '\r', '\r', '\t', '\u001b', '\u001b', '\b', ' ', ' '
	m["delete"], m["del"] = runeOf(kb.Delete), runeOf(kb.Delete)
	m["arrowup"], m["up"] = runeOf(kb.ArrowUp), runeOf(kb.ArrowUp)
	m["arrowdown"], m["down"] = runeOf(kb.ArrowDown), runeOf(kb.ArrowDown)
	m["arrowleft"], m["left"] = runeOf(kb.ArrowLeft), runeOf(kb.ArrowLeft)
	m["arrowright"], m["right"] = runeOf(kb.ArrowRight), runeOf(kb.ArrowRight)
	m["home"], m["end"], m["pageup"], m["pagedown"], m["insert"] = runeOf(kb.Home), runeOf(kb.End), runeOf(kb.PageUp), runeOf(kb.PageDown), runeOf(kb.Insert)
	return m
}()

func runeOf(s string) rune {
	for _, r := range s {
		return r
	}
	return 0
}

// KeyNames lists the key names accepted by press actions.
func KeyNames() []string {
	seen := map[string]bool{}
	var out []string
	for _, k := range kb.Keys {
		for _, n := range []string{k.Code, k.Key} {
			if n != "" && len(n) > 1 && !seen[n] {
				seen[n] = true
				out = append(out, n)
			}
		}
	}
	sort.Strings(out)
	return out
}

// parseShortcut splits "Control+Shift+a" into modifiers and the key string.
func parseShortcut(s string) ([]kb.Modifier, string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, "", NewError(CodeInvalidArgument, "key is required")
	}
	parts := strings.Split(s, "+")
	if len(parts) == 1 {
		return nil, keyString(parts[0]), nil
	}
	// Allow "Control++" to mean Control and the plus key.
	key := parts[len(parts)-1]
	if key == "" {
		key = "+"
		parts = parts[:len(parts)-1]
	}
	mods, err := parseModifiers(parts[:len(parts)-1])
	if err != nil {
		return nil, "", err
	}
	return mods, keyString(key), nil
}

// keyString resolves a key name to the character chromedp expects.
func keyString(name string) string {
	if len([]rune(name)) == 1 {
		return name
	}
	if r, ok := keyByName[strings.ToLower(name)]; ok {
		return string(r)
	}
	return name
}

func mouseButton(name string) (input.MouseButton, error) {
	switch strings.ToLower(name) {
	case "", "left":
		return input.MouseButtonLeft, nil
	case "right":
		return input.MouseButtonRight, nil
	case "middle":
		return input.MouseButtonMiddle, nil
	case "back":
		return input.MouseButtonBack, nil
	case "forward":
		return input.MouseButtonForward, nil
	case "none":
		return input.MouseButtonNone, nil
	}
	return "", NewError(CodeInvalidArgument, "unknown mouse button %q", name)
}

// clickWaitState maps the click waitFor option to an element state.
func clickWaitState(waitFor string) (string, error) {
	switch waitFor {
	case "", "visible":
		return "visible", nil
	case "enabled":
		return "enabled", nil
	case "attached":
		return "attached", nil
	default:
		return "", NewError(CodeInvalidArgument, "unknown waitFor %q", waitFor)
	}
}

// Click clicks an element or a viewport point.
func (p *Page) Click(ctx context.Context, o ClickOptions) (*ActionResult, error) {
	if o.Selector == "" && o.X == 0 && o.Y == 0 {
		return nil, NewError(CodeInvalidArgument, "selector or coordinates are required")
	}
	if err := checkPointer(o.X, o.Y); err != nil {
		return nil, err
	}
	mods, err := parseModifiers(o.Modifiers)
	if err != nil {
		return nil, err
	}
	btn, err := mouseButton(o.Button)
	if err != nil {
		return nil, err
	}
	state, err := clickWaitState(o.WaitFor)
	if err != nil {
		return nil, err
	}
	count := o.ClickCount
	if count <= 0 {
		count = 1
	}
	var res *ActionResult
	err = p.Do(ctx, o.Timeout.Duration(), func(ctx context.Context) error {
		start := time.Now()
		before := p.currentLoaderID()
		opts := []chromedp.MouseOption{chromedp.ButtonType(btn), chromedp.ClickCount(count), chromedp.ButtonModifiers(mods...)}
		x, y := o.X, o.Y
		if o.Selector != "" {
			ref := ElementRef{Selector: o.Selector, FrameRef: o.FrameRef}
			if err := p.waitElementState(ctx, ref, state); err != nil {
				return err
			}
			rect, err := p.elementRectIn(ctx, ref, true)
			if err != nil {
				return err
			}
			if rect.Width == 0 && rect.Height == 0 {
				return NewError(CodeElementNotFound, "element %q has no box to click", o.Selector)
			}
			x, y = rect.ViewportX+rect.Width/2, rect.ViewportY+rect.Height/2
		}
		if err := chromedp.Do(ctx, chromedp.MouseClickXY(x, y, opts...)); err != nil {
			return AsError(err)
		}
		res = p.actionResult(start, map[string]float64{"x": x, "y": y})
		if o.WaitForNavigation {
			nav, err := p.waitNavigationAfter(ctx, before, o.WaitUntil)
			if err != nil {
				return err
			}
			res.Navigation = nav
			res.URL = nav.URL
			res.DurationMs = time.Since(start).Milliseconds()
		}
		return nil
	})
	return res, err
}

// waitNavigationAfter waits for a navigation that started after before.
func (p *Page) waitNavigationAfter(ctx context.Context, before cdp.LoaderID, waitUntil string) (*NavigateResult, error) {
	wu, err := normaliseWaitUntil(waitUntil)
	if err != nil {
		return nil, err
	}
	start := time.Now()
	loader, err := p.waitNewLoader(ctx, before)
	if err != nil {
		return nil, err
	}
	if wu != "none" {
		if err := p.waitLifecycle(ctx, loader, wu); err != nil {
			return nil, err
		}
	}
	res := &NavigateResult{LoaderID: string(loader)}
	p.fillNavigateResult(ctx, res, loader)
	res.DurationMs = time.Since(start).Milliseconds()
	return res, nil
}

// Type sends key events character by character, optionally into an element.
func (p *Page) Type(ctx context.Context, o TypeOptions) (*ActionResult, error) {
	if o.Text == "" {
		return nil, NewError(CodeInvalidArgument, "text is required")
	}
	if len(o.Text) > 100000 {
		return nil, NewError(CodeInvalidArgument, "text exceeds 100000 characters")
	}
	var res *ActionResult
	err := p.Do(ctx, o.Timeout.Duration(), func(ctx context.Context) error {
		start := time.Now()
		if o.Selector != "" {
			ref := ElementRef{Selector: o.Selector, FrameRef: o.FrameRef}
			if err := p.elementAction(ctx, ref, "focus", "visible"); err != nil {
				return err
			}
			if o.Clear {
				if err := p.elementAction(ctx, ref, "clear", "attached"); err != nil {
					return err
				}
			}
		}
		switch strings.ToLower(o.Mode) {
		case "", "keys":
		case "insert":
			if _, err := call(ctx, p, input.InsertText, input.InsertTextParams{Text: o.Text}); err != nil {
				return WrapError(CodeProtocol, err, "insert text")
			}
			res = p.actionResult(start, map[string]string{"mode": "insert"})
			return nil
		case "ime":
			runes := []rune(o.Text)
			for i := 1; i <= len(runes); i++ {
				composed := string(runes[:i])
				if _, err := call(ctx, p, input.ImeSetComposition, input.ImeSetCompositionParams{Text: composed, SelectionStart: int64(len(composed)), SelectionEnd: int64(len(composed))}); err != nil {
					return WrapError(CodeProtocol, err, "ime composition")
				}
				if o.DelayMs > 0 && i < len(runes) {
					if err := sleepCtx(ctx, time.Duration(o.DelayMs)*time.Millisecond); err != nil {
						return err
					}
				}
			}
			if _, err := call(ctx, p, input.InsertText, input.InsertTextParams{Text: o.Text}); err != nil {
				return WrapError(CodeProtocol, err, "commit composition")
			}
			res = p.actionResult(start, map[string]string{"mode": "ime"})
			return nil
		default:
			return NewError(CodeInvalidArgument, "mode must be keys, insert or ime")
		}
		if o.DelayMs <= 0 {
			if err := chromedp.Do(ctx, chromedp.KeyEvent(o.Text, asKeyboard)); err != nil {
				return AsError(err)
			}
			res = p.actionResult(start, nil)
			return nil
		}
		for _, r := range o.Text {
			if err := chromedp.Do(ctx, chromedp.KeyEvent(string(r), asKeyboard)); err != nil {
				return AsError(err)
			}
			if err := sleepCtx(ctx, time.Duration(o.DelayMs)*time.Millisecond); err != nil {
				return err
			}
		}
		res = p.actionResult(start, nil)
		return nil
	})
	return res, err
}

// Fill sets a form control value directly, dispatching input/change events.
func (p *Page) Fill(ctx context.Context, o FillOptions) (*ActionResult, error) {
	if o.Selector == "" {
		return nil, NewError(CodeInvalidArgument, "selector is required")
	}
	var res *ActionResult
	err := p.Do(ctx, o.Timeout.Duration(), func(ctx context.Context) error {
		start := time.Now()
		ref := ElementRef{Selector: o.Selector, FrameRef: o.FrameRef}
		if err := p.waitElementState(ctx, ref, "attached"); err != nil {
			return err
		}
		var v any
		if err := p.callJSFrameInto(ctx, o.FrameRef, jsFill, map[string]any{"selector": o.Selector, "value": o.Value}, &v); err != nil {
			return err
		}
		res = p.actionResult(start, v)
		return nil
	})
	return res, err
}

// Press presses a key or shortcut.
func (p *Page) Press(ctx context.Context, o PressOptions) (*ActionResult, error) {
	mods, key, err := parseShortcut(o.Key)
	if err != nil {
		return nil, err
	}
	count := o.Count
	if count <= 0 {
		count = 1
	}
	if count > 1000 {
		return nil, NewError(CodeInvalidArgument, "count must not exceed 1000")
	}
	var res *ActionResult
	err = p.Do(ctx, o.Timeout.Duration(), func(ctx context.Context) error {
		start := time.Now()
		if o.Selector != "" {
			if err := p.elementAction(ctx, ElementRef{Selector: o.Selector, FrameRef: o.FrameRef}, "focus", "attached"); err != nil {
				return err
			}
		}
		for i := 0; i < count; i++ {
			if err := chromedp.Do(ctx, chromedp.KeyEvent(key, chromedp.KeyModifiers(mods...), asKeyboard)); err != nil {
				return AsError(err)
			}
			if o.DelayMs > 0 && i < count-1 {
				if err := sleepCtx(ctx, time.Duration(o.DelayMs)*time.Millisecond); err != nil {
					return err
				}
			}
		}
		res = p.actionResult(start, nil)
		return nil
	})
	return res, err
}

// Hover moves the mouse over an element or point.
func (p *Page) Hover(ctx context.Context, ref ElementRef, x, y float64) (*ActionResult, error) {
	if err := checkPointer(x, y); err != nil {
		return nil, err
	}
	var res *ActionResult
	err := p.Do(ctx, 0, func(ctx context.Context) error {
		start := time.Now()
		if ref.Selector != "" {
			if err := p.waitElementState(ctx, ref, "visible"); err != nil {
				return err
			}
			rect, err := p.elementRectIn(ctx, ref, true)
			if err != nil {
				return err
			}
			x, y = rect.ViewportX+rect.Width/2, rect.ViewportY+rect.Height/2
		}
		if err := chromedp.Do(ctx, chromedp.MouseEvent(chromedp.MouseMoved, x, y)); err != nil {
			return AsError(err)
		}
		res = p.actionResult(start, map[string]float64{"x": x, "y": y})
		return nil
	})
	return res, err
}

// elementAction runs one of the DOM-only element actions (focus, blur,
// clear, scrollIntoView, submit) after waiting for the element state.
// Callers hold the page lock.
func (p *Page) elementAction(ctx context.Context, ref ElementRef, action, state string) error {
	if strings.TrimSpace(ref.Selector) == "" {
		return NewError(CodeInvalidArgument, "selector is required")
	}
	timeoutMs := int64(30000)
	if dl, ok := ctx.Deadline(); ok {
		if remaining := time.Until(dl).Milliseconds() - 100; remaining > 50 {
			timeoutMs = remaining
		} else {
			timeoutMs = 50
		}
	}
	var v any
	err := p.callJSFrameInto(ctx, ref.FrameRef, jsElementAction, map[string]any{"selector": ref.Selector, "action": action, "state": state, "timeoutMs": timeoutMs}, &v)
	if err != nil {
		return classifyWaitError(ctx, err, "selector "+ref.Selector)
	}
	return nil
}

// Focus focuses an element.
func (p *Page) Focus(ctx context.Context, ref ElementRef) (*ActionResult, error) {
	return p.simpleElementAction(ctx, ref, "focus")
}

// Blur removes focus from an element.
func (p *Page) Blur(ctx context.Context, ref ElementRef) (*ActionResult, error) {
	return p.simpleElementAction(ctx, ref, "blur")
}

// Clear empties an input.
func (p *Page) Clear(ctx context.Context, ref ElementRef) (*ActionResult, error) {
	return p.simpleElementAction(ctx, ref, "clear")
}

// Submit submits the form containing an element.
func (p *Page) Submit(ctx context.Context, ref ElementRef, waitForNavigation bool, waitUntil string) (*ActionResult, error) {
	if ref.Selector == "" {
		return nil, NewError(CodeInvalidArgument, "selector is required")
	}
	var res *ActionResult
	err := p.Do(ctx, 0, func(ctx context.Context) error {
		start := time.Now()
		before := p.currentLoaderID()
		if err := p.elementAction(ctx, ref, "submit", "attached"); err != nil {
			return err
		}
		res = p.actionResult(start, nil)
		if waitForNavigation {
			nav, err := p.waitNavigationAfter(ctx, before, waitUntil)
			if err != nil {
				return err
			}
			res.Navigation = nav
			res.URL = nav.URL
			res.DurationMs = time.Since(start).Milliseconds()
		}
		return nil
	})
	return res, err
}

// ScrollIntoView scrolls an element into the viewport.
func (p *Page) ScrollIntoView(ctx context.Context, ref ElementRef) (*ActionResult, error) {
	return p.simpleElementAction(ctx, ref, "scrollIntoView")
}

func (p *Page) simpleElementAction(ctx context.Context, ref ElementRef, action string) (*ActionResult, error) {
	if ref.Selector == "" {
		return nil, NewError(CodeInvalidArgument, "selector is required")
	}
	var res *ActionResult
	err := p.Do(ctx, 0, func(ctx context.Context) error {
		start := time.Now()
		if err := p.elementAction(ctx, ref, action, "attached"); err != nil {
			return err
		}
		res = p.actionResult(start, nil)
		return nil
	})
	return res, err
}

// Select chooses options in a select element.
func (p *Page) Select(ctx context.Context, o SelectOptions) (*ActionResult, error) {
	if o.Selector == "" {
		return nil, NewError(CodeInvalidArgument, "selector is required")
	}
	if len(o.Values)+len(o.Labels)+len(o.Indexes) == 0 {
		return nil, NewError(CodeInvalidArgument, "values, labels or indexes are required")
	}
	var res *ActionResult
	err := p.Do(ctx, 0, func(ctx context.Context) error {
		start := time.Now()
		if err := p.waitElementState(ctx, ElementRef{Selector: o.Selector, FrameRef: o.FrameRef}, "attached"); err != nil {
			return err
		}
		var selected []string
		if err := p.callJSFrameInto(ctx, o.FrameRef, jsSelect, o, &selected); err != nil {
			return err
		}
		res = p.actionResult(start, selected)
		return nil
	})
	return res, err
}

// SetChecked checks or unchecks a checkbox / radio.
func (p *Page) SetChecked(ctx context.Context, ref ElementRef, checked bool) (*ActionResult, error) {
	v := "false"
	if checked {
		v = "true"
	}
	return p.Fill(ctx, FillOptions{Selector: ref.Selector, FrameRef: ref.FrameRef, Value: v})
}

// wheelParams is Input.dispatchMouseEvent for a wheel. The generated parameters leave a delta out when it is zero, and
// Chromium refuses a wheel event that does not carry both ("'deltaX' and 'deltaY' are expected for mouseWheel event"),
// which is what every wheel that moves along one axis only is.
type wheelParams struct {
	Type      input.DispatchMouseEventType `json:"type"`
	X         float64                      `json:"x"`
	Y         float64                      `json:"y"`
	Modifiers int64                        `json:"modifiers,omitempty"`
	DeltaX    float64                      `json:"deltaX"`
	DeltaY    float64                      `json:"deltaY"`
}

var dispatchWheel = cdp.Command[wheelParams, cdp.Empty]{Method: input.CommandDispatchMouseEvent}

// wheel turns the mouse wheel at a position of the viewport.
func (p *Page) wheel(ctx context.Context, x, y, deltaX, deltaY float64, mods []kb.Modifier) error {
	_, err := call(ctx, p, dispatchWheel, wheelParams{Type: chromedp.MouseWheel, X: x, Y: y, Modifiers: modifierMask(mods), DeltaX: deltaX, DeltaY: deltaY})
	return err
}

// Scroll scrolls the page.
func (p *Page) Scroll(ctx context.Context, o ScrollOptions) (*ActionResult, error) {
	// Only a turn of the wheel is a pointer event: the other ways to scroll run in the page, which stops at its end.
	if o.Wheel {
		if err := checkPointer(o.X, o.Y, o.DeltaX, o.DeltaY); err != nil {
			return nil, err
		}
	}
	var res *ActionResult
	err := p.Do(ctx, 0, func(ctx context.Context) error {
		start := time.Now()
		if o.ScrollToBottom {
			if err := p.scrollToBottom(ctx, o.StepDelayMs); err != nil {
				return err
			}
		}
		if o.Wheel {
			if err := p.wheel(ctx, o.X, o.Y, o.DeltaX, o.DeltaY, nil); err != nil {
				return AsError(err)
			}
		} else if !o.ScrollToBottom || o.Selector != "" || o.To != "" || o.X != 0 || o.Y != 0 || o.DeltaX != 0 || o.DeltaY != 0 {
			var pos ScrollPosition
			if err := p.callJSFrameInto(ctx, o.FrameRef, jsScroll, o, &pos); err != nil {
				return err
			}
			res = p.actionResult(start, pos)
			return nil
		}
		var pos ScrollPosition
		_ = p.callJSFrameInto(ctx, o.FrameRef, jsScroll, map[string]any{"deltaX": 0, "deltaY": 0}, &pos)
		res = p.actionResult(start, pos)
		return nil
	})
	return res, err
}

// Upload sets files on a file input.
func (p *Page) Upload(ctx context.Context, o UploadOptions) (*ActionResult, error) {
	if o.Selector == "" {
		return nil, NewError(CodeInvalidArgument, "selector is required")
	}
	if len(o.Files) == 0 {
		return nil, NewError(CodeInvalidArgument, "at least one file is required")
	}
	if max := p.engine.lim().MaxUploadFiles; max > 0 && len(o.Files) > max {
		return nil, NewError(CodeInvalidArgument, "at most %d files per upload (limits.maxUploadFiles)", max)
	}
	dir, err := os.MkdirTemp(p.engine.downloadDir, "upload-")
	if err != nil {
		return nil, WrapError(CodeInternal, err, "create upload directory")
	}
	var paths []string
	var total int64
	for i, f := range o.Files {
		data, err := base64.StdEncoding.DecodeString(f.ContentBase64)
		if err != nil {
			_ = os.RemoveAll(dir)
			return nil, NewError(CodeInvalidArgument, "files[%d].contentBase64 is not valid base64", i)
		}
		total += int64(len(data))
		if max := p.engine.lim().MaxUploadBytes; max > 0 && total > max {
			_ = os.RemoveAll(dir)
			return nil, NewError(CodeLimitExceeded, "upload exceeds %d bytes", max)
		}
		name := filepath.Base(f.Name)
		if name == "" || name == "." || name == string(filepath.Separator) {
			name = "file" + string(rune('0'+i))
		}
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, data, 0o600); err != nil {
			_ = os.RemoveAll(dir)
			return nil, WrapError(CodeInternal, err, "write upload")
		}
		paths = append(paths, path)
	}
	var res *ActionResult
	err = p.Do(ctx, 0, func(ctx context.Context) error {
		start := time.Now()
		ref := ElementRef{Selector: o.Selector, FrameRef: o.FrameRef}
		if err := p.waitElementState(ctx, ref, "attached"); err != nil {
			return err
		}
		fid, err := p.resolveFrame(ctx, o.FrameRef)
		if err != nil {
			return err
		}
		obj, err := p.resolveElementObject(ctx, fid, o.Selector)
		if err != nil {
			return err
		}
		defer func() {
			_, _ = call(ctx, p, runtime.ReleaseObject, runtime.ReleaseObjectParams{ObjectID: obj.ObjectID})
		}()
		if _, err := call(ctx, p, dom.SetFileInputFiles, dom.SetFileInputFilesParams{Files: paths, ObjectID: obj.ObjectID}); err != nil {
			return WrapError(CodeInvalidArgument, err, "set files on %q (is it an input[type=file]?)", o.Selector)
		}
		res = p.actionResult(start, map[string]int{"files": len(paths)})
		return nil
	})
	// Chromium reads the files when the form is submitted, so keep them for a while.
	go func() {
		time.Sleep(10 * time.Minute)
		_ = os.RemoveAll(dir)
	}()
	return res, err
}

// Mouse dispatches a raw mouse event.
func (p *Page) Mouse(ctx context.Context, o MouseOptions) (*ActionResult, error) {
	if err := checkPointer(o.X, o.Y, o.DeltaX, o.DeltaY); err != nil {
		return nil, err
	}
	mods, err := parseModifiers(o.Modifiers)
	if err != nil {
		return nil, err
	}
	btn, err := mouseButton(o.Button)
	if err != nil {
		return nil, err
	}
	var res *ActionResult
	err = p.Do(ctx, 0, func(ctx context.Context) error {
		start := time.Now()
		opts := []chromedp.MouseOption{chromedp.ButtonType(btn), chromedp.ButtonModifiers(mods...)}
		if o.ClickCount > 0 {
			opts = append(opts, chromedp.ClickCount(o.ClickCount))
		}
		var typ input.DispatchMouseEventType
		switch strings.ToLower(o.Type) {
		case "move":
			typ = chromedp.MouseMoved
			if o.Button == "" {
				opts[0] = chromedp.ButtonType(input.MouseButtonNone)
			}
		case "down":
			typ = chromedp.MousePressed
		case "up":
			typ = chromedp.MouseReleased
		case "wheel":
			if err := p.wheel(ctx, o.X, o.Y, o.DeltaX, o.DeltaY, mods); err != nil {
				return AsError(err)
			}
			res = p.actionResult(start, nil)
			return nil
		case "click":
			if err := chromedp.Do(ctx, chromedp.MouseClickXY(o.X, o.Y, opts...)); err != nil {
				return AsError(err)
			}
			res = p.actionResult(start, nil)
			return nil
		case "dblclick":
			opts = append(opts, chromedp.ClickCount(2))
			if err := chromedp.Do(ctx, chromedp.MouseClickXY(o.X, o.Y, opts...)); err != nil {
				return AsError(err)
			}
			res = p.actionResult(start, nil)
			return nil
		default:
			return NewError(CodeInvalidArgument, "unknown mouse event type %q", o.Type)
		}
		if err := chromedp.Do(ctx, chromedp.MouseEvent(typ, o.X, o.Y, opts...)); err != nil {
			return AsError(err)
		}
		res = p.actionResult(start, nil)
		return nil
	})
	return res, err
}

// Keyboard dispatches a raw keyboard event.
func (p *Page) Keyboard(ctx context.Context, o KeyboardOptions) (*ActionResult, error) {
	mods, err := parseModifiers(o.Modifiers)
	if err != nil {
		return nil, err
	}
	var res *ActionResult
	err = p.Do(ctx, 0, func(ctx context.Context) error {
		start := time.Now()
		switch strings.ToLower(o.Type) {
		case "press":
			if err := chromedp.Do(ctx, chromedp.KeyEvent(keyString(o.Key), chromedp.KeyModifiers(mods...), asKeyboard)); err != nil {
				return AsError(err)
			}
		case "down", "up":
			params := keyParams(o.Key, mods)
			if strings.ToLower(o.Type) == "down" {
				params.Type = input.DispatchKeyEventTypeKeyDown
			} else {
				params.Type = input.DispatchKeyEventTypeKeyUp
			}
			if _, err := call(ctx, p, input.DispatchKeyEvent, params); err != nil {
				return WrapError(CodeProtocol, err, "dispatch key event")
			}
		case "inserttext":
			if o.Text == "" {
				return NewError(CodeInvalidArgument, "text is required for insertText")
			}
			if _, err := call(ctx, p, input.InsertText, input.InsertTextParams{Text: o.Text}); err != nil {
				return WrapError(CodeProtocol, err, "insert text")
			}
		default:
			return NewError(CodeInvalidArgument, "unknown keyboard event type %q", o.Type)
		}
		res = p.actionResult(start, nil)
		return nil
	})
	return res, err
}

// asKeyboard sends a key press as a keyboard does. chromedp marks the key going down "keyDown", without text, and sends its
// character after it, and Chrome then gives a page that cancelled the key the character anyway. A keyboard sends "rawKeyDown",
// and a page that cancels that, as a search box does with the key that opens it, gets no character.
func asKeyboard(p *input.DispatchKeyEventParams) {
	if p.Type == input.DispatchKeyEventTypeKeyDown {
		p.Type = input.DispatchKeyEventTypeRawKeyDown
	}
}

func keyParams(name string, mods []kb.Modifier) input.DispatchKeyEventParams {
	params := input.DispatchKeyEventParams{Modifiers: modifierMask(mods)}
	s := keyString(name)
	for _, r := range s {
		if k, ok := kb.Keys[r]; ok {
			params.Key, params.Code, params.WindowsVirtualKeyCode, params.NativeVirtualKeyCode = k.Key, k.Code, k.Windows, k.Native
			if k.Print {
				params.Text, params.UnmodifiedText = k.Text, k.Unmodified
			}
			return params
		}
		params.Key = string(r)
		params.Text = string(r)
		params.UnmodifiedText = string(r)
	}
	if params.Key == "" {
		params.Key = name
		params.Code = name
	}
	return params
}

// Drag drags an element or point onto another with mouse events.
func (p *Page) Drag(ctx context.Context, o DragOptions) (*ActionResult, error) {
	if err := checkPointer(o.FromX, o.FromY, o.ToX, o.ToY); err != nil {
		return nil, err
	}
	var res *ActionResult
	err := p.Do(ctx, 0, func(ctx context.Context) error {
		start := time.Now()
		steps := o.Steps
		if steps <= 0 {
			steps = 10
		}
		fx, fy, tx, ty := o.FromX, o.FromY, o.ToX, o.ToY
		if o.FromSelector != "" {
			ref := ElementRef{Selector: o.FromSelector, FrameRef: o.FrameRef}
			if err := p.waitElementState(ctx, ref, "visible"); err != nil {
				return err
			}
			r, err := p.elementRectIn(ctx, ref, true)
			if err != nil {
				return err
			}
			fx, fy = r.ViewportX+r.Width/2, r.ViewportY+r.Height/2
		}
		if o.ToSelector != "" {
			ref := ElementRef{Selector: o.ToSelector, FrameRef: o.FrameRef}
			if err := p.waitElementState(ctx, ref, "attached"); err != nil {
				return err
			}
			r, err := p.elementRectIn(ctx, ref, false)
			if err != nil {
				return err
			}
			tx, ty = r.ViewportX+r.Width/2, r.ViewportY+r.Height/2
		}
		if err := chromedp.Do(ctx, chromedp.DragAndDropXY(fx, fy, tx, ty, steps)); err != nil {
			return AsError(err)
		}
		res = p.actionResult(start, map[string]float64{"fromX": fx, "fromY": fy, "toX": tx, "toY": ty})
		return nil
	})
	return res, err
}

// Tap performs a touch tap on an element or point.
func (p *Page) Tap(ctx context.Context, o TapOptions) (*ActionResult, error) {
	if err := checkPointer(o.X, o.Y); err != nil {
		return nil, err
	}
	var res *ActionResult
	err := p.Do(ctx, 0, func(ctx context.Context) error {
		start := time.Now()
		x, y := o.X, o.Y
		if o.Selector != "" {
			ref := ElementRef{Selector: o.Selector, FrameRef: o.FrameRef}
			if err := p.waitElementState(ctx, ref, "visible"); err != nil {
				return err
			}
			r, err := p.elementRectIn(ctx, ref, true)
			if err != nil {
				return err
			}
			x, y = r.ViewportX+r.Width/2, r.ViewportY+r.Height/2
		}
		if err := chromedp.Do(ctx, chromedp.TapXY(x, y)); err != nil {
			return AsError(err)
		}
		res = p.actionResult(start, map[string]float64{"x": x, "y": y})
		return nil
	})
	return res, err
}

// ClipboardContent is what the page's clipboard holds.
type ClipboardContent struct {
	Text        string   `json:"text" doc:"Plain text content."`
	HTML        string   `json:"html,omitempty" doc:"HTML flavour when present."`
	ImageBase64 string   `json:"imageBase64,omitempty" doc:"Image flavour (base64) when present."`
	ImageType   string   `json:"imageType,omitempty" doc:"MIME type of the image flavour."`
	Types       []string `json:"types" doc:"MIME types present on the clipboard."`
}

// grantClipboard lets the origin of the page use the clipboard.
func (p *Page) grantClipboard(ctx context.Context) error {
	return clipboardGrantError(p.grantPermissions(ctx, []string{"clipboard-read", "clipboard-write"}))
}

// clipboardGrantError tells the page that has no clipboard from the request that asked for something that cannot be
// done. An origin that cannot hold a permission (a blank page, a data: URL) has no clipboard to ask for, which is the
// state of the page, as it is for a document that has no clipboard API, and not a mistake of the caller.
func clipboardGrantError(err error) error {
	if err != nil && strings.Contains(err.Error(), "opaque origin") {
		return WrapError(CodeJSException, err, "the page has no clipboard: its origin cannot be granted permissions")
	}
	return err
}

// ClipboardWrite sets the clipboard of the page's browser context. Headless
// Chromium keeps an in-memory clipboard, so pasting with Control+V and
// scripts reading navigator.clipboard both see the value.
func (p *Page) ClipboardWrite(ctx context.Context, text, html string) error {
	return p.Do(ctx, 0, func(ctx context.Context) error {
		if err := p.grantClipboard(ctx); err != nil {
			return err
		}
		args := map[string]any{"op": "write", "text": text}
		if html != "" {
			args["html"] = html
		}
		_, err := p.callJS(ctx, jsClipboard, args)
		return err
	})
}

// ClipboardRead returns the clipboard content as seen by the page.
func (p *Page) ClipboardRead(ctx context.Context) (*ClipboardContent, error) {
	var out ClipboardContent
	err := p.Do(ctx, 0, func(ctx context.Context) error {
		if err := p.grantClipboard(ctx); err != nil {
			return err
		}
		return p.callJSInto(ctx, jsClipboard, map[string]any{"op": "read"}, &out)
	})
	if err != nil {
		return nil, err
	}
	if out.Types == nil {
		out.Types = []string{}
	}
	return &out, nil
}
