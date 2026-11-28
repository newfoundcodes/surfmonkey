package golden

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// Run is a piece of text that a page draws at one place.
type Run struct {
	// X and Y are the distance of the start of the text from the top left corner of the page, in points.
	X, Y float64
	// End is where the text ends on its line, and Size the size of its font, in points.
	End, Size float64
	Text      string
}

// Page is what one page of a PDF draws.
type Page struct {
	Width, Height float64
	Runs          []Run
}

// Text is the text of a PDF document as it is printed on its pages.
type Text struct{ Pages []Page }

// String writes the text the way the goldens keep it: the size of each page, then the text of its lines, from the top
// down and from the left on a line, each with the place where it starts in whole points. Pieces of a line that are
// close to one another are one piece, however the browser cut them (it starts a new one where the font kerns, and
// where an element ends), so a document that wraps a line elsewhere, breaks its pages elsewhere or draws a heading a
// point lower reads differently, and one that only cuts its text differently does not.
func (t Text) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "pages %d\n", len(t.Pages))
	for i, p := range t.Pages {
		fmt.Fprintf(&b, "\npage %d %sx%s\n", i+1, trim(p.Width), trim(p.Height))
		for _, r := range p.Runs {
			fmt.Fprintf(&b, "(%d,%d) %s\n", int(math.Round(r.X)), int(math.Round(r.Y)), r.Text)
		}
	}
	return b.String()
}

// Plain writes the text of the pages as lines without where they start: the pieces that are on one line (the cells of
// a table, the two ends of a header) are joined with a space.
func (t Text) Plain() string {
	var b strings.Builder
	fmt.Fprintf(&b, "pages %d\n", len(t.Pages))
	for i, p := range t.Pages {
		fmt.Fprintf(&b, "\npage %d %sx%s\n", i+1, trim(p.Width), trim(p.Height))
		for k := 0; k < len(p.Runs); {
			line := p.Runs[k].Text
			l := k + 1
			for ; l < len(p.Runs) && p.Runs[l].Y == p.Runs[k].Y; l++ {
				line += " " + p.Runs[l].Text
			}
			fmt.Fprintf(&b, "%s\n", strings.Join(strings.Fields(line), " "))
			k = l
		}
	}
	return b.String()
}

func trim(f float64) string {
	return strings.TrimRight(strings.TrimRight(strconv.FormatFloat(f, 'f', 2, 64), "0"), ".")
}

// PDFText reads the text that the pages of a PDF document draw.
//
// It follows the text operators of the content streams of the pages (and of the forms that they draw), through the
// matrices that place them, and turns the codes of the strings into text with the ToUnicode map of the font that
// is selected. That is how documents are written by the printing of a browser, which is what it is for; it is not
// a reader of every PDF there is.
func PDFText(data []byte) (*Text, error) {
	conf := model.NewStatelessConfiguration()
	conf.ValidationMode = model.ValidationRelaxed
	ctx, err := api.ReadValidateAndOptimize(context.Background(), bytes.NewReader(data), conf, nil)
	if err != nil {
		return nil, fmt.Errorf("read the pdf: %w", err)
	}
	out := &Text{}
	for n := 1; n <= ctx.PageCount; n++ {
		d, _, inh, err := ctx.PageDict(context.Background(), n, false)
		if err != nil {
			return nil, fmt.Errorf("page %d: %w", n, err)
		}
		page := Page{}
		if inh != nil && inh.MediaBox != nil {
			page.Width, page.Height = inh.MediaBox.Width(), inh.MediaBox.Height()
		}
		content, err := ctx.PageContent(d, n)
		if err != nil && !errors.Is(err, model.ErrNoContent) {
			return nil, fmt.Errorf("page %d: %w", n, err)
		}
		var resources types.Dict
		if inh != nil {
			resources = inh.Resources
		}
		r := &reader{ctx: ctx, page: &page, fonts: map[string]*font{}}
		r.run(content, resources, matrix{1, 0, 0, 1, 0, 0}, 0)
		page.Runs = lines(page.Runs)
		out.Pages = append(out.Pages, page)
	}
	return out, nil
}

// matrix is [a b c d e f], the transformation matrix of the PDF specification.
type matrix [6]float64

// times is m followed by n: a point goes through m, then n.
func (m matrix) times(n matrix) matrix {
	return matrix{
		m[0]*n[0] + m[1]*n[2], m[0]*n[1] + m[1]*n[3],
		m[2]*n[0] + m[3]*n[2], m[2]*n[1] + m[3]*n[3],
		m[4]*n[0] + m[5]*n[2] + n[4], m[4]*n[1] + m[5]*n[3] + n[5],
	}
}

// reader walks the operators of one page.
type reader struct {
	ctx   *model.Context
	page  *Page
	fonts map[string]*font // by the number of the font object
}

// state is the graphics state that the operators change.
type state struct {
	ctm        matrix
	tm, tlm    matrix
	font       *font
	size, lead float64
}

const (
	maxFormDepth   = 8
	maxStreamBytes = 16 << 20 // what a content stream or a font map may decode to
)

// run executes a content stream.
func (r *reader) run(content []byte, resources types.Dict, ctm matrix, depth int) {
	st := state{ctm: ctm, tm: matrix{1, 0, 0, 1, 0, 0}, tlm: matrix{1, 0, 0, 1, 0, 0}}
	var stack []state
	var operands []any
	lex := lexer{b: content}
	for {
		tok, ok := lex.next()
		if !ok {
			return
		}
		if tok.kind != tokOperator {
			operands = append(operands, tok.value)
			continue
		}
		args := operands
		operands = operands[:0:0]
		switch tok.op {
		case "q":
			stack = append(stack, st)
		case "Q":
			if len(stack) > 0 {
				st = stack[len(stack)-1]
				stack = stack[:len(stack)-1]
			}
		case "cm":
			if m, ok := numbers(args, 6); ok {
				st.ctm = matrix(m).times(st.ctm)
			}
		case "BT":
			st.tm, st.tlm = matrix{1, 0, 0, 1, 0, 0}, matrix{1, 0, 0, 1, 0, 0}
		case "Tf":
			if len(args) == 2 {
				if name, ok := args[0].(types.Name); ok {
					st.font = r.font(resources, string(name))
				}
				if f, ok := args[1].(float64); ok {
					st.size = f
				}
			}
		case "TL":
			if m, ok := numbers(args, 1); ok {
				st.lead = m[0]
			}
		case "Tm":
			if m, ok := numbers(args, 6); ok {
				st.tm, st.tlm = matrix(m), matrix(m)
			}
		case "Td", "TD":
			if m, ok := numbers(args, 2); ok {
				if tok.op == "TD" {
					st.lead = -m[1]
				}
				st.tlm = matrix{1, 0, 0, 1, m[0], m[1]}.times(st.tlm)
				st.tm = st.tlm
			}
		case "T*":
			st.tlm = matrix{1, 0, 0, 1, 0, -st.lead}.times(st.tlm)
			st.tm = st.tlm
		case "Tj":
			if len(args) == 1 {
				r.show(&st, args[:1])
			}
		case "'", "\"":
			st.tlm = matrix{1, 0, 0, 1, 0, -st.lead}.times(st.tlm)
			st.tm = st.tlm
			if len(args) > 0 {
				r.show(&st, args[len(args)-1:])
			}
		case "TJ":
			if len(args) == 1 {
				if arr, ok := args[0].([]any); ok {
					r.show(&st, arr)
				}
			}
		case "Do":
			if len(args) == 1 && depth < maxFormDepth {
				if name, ok := args[0].(types.Name); ok {
					r.form(resources, string(name), st.ctm, depth)
				}
			}
		}
	}
}

// show draws the strings of a Tj or a TJ operator as one run. A number between them moves the text back by that
// many thousandths of the font size, and a large one is the space between two words.
func (r *reader) show(st *state, items []any) {
	var b strings.Builder
	units := 0.0 // the width of the run in thousandths of the size of the font
	for _, it := range items {
		switch v := it.(type) {
		case []byte:
			text, w := st.font.decode(v)
			b.WriteString(text)
			units += w
		case float64:
			if v <= -200 {
				b.WriteByte(' ')
			}
			units -= v
		}
	}
	text := b.String()
	if strings.TrimSpace(text) == "" {
		return
	}
	// The text rendering matrix is the text matrix followed by the matrix of the page; its translation is where the
	// first glyph is drawn, in the space of the page (the origin at the lower left corner).
	m := st.tm.times(st.ctm)
	size := st.size * math.Hypot(m[2], m[3])
	r.page.Runs = append(r.page.Runs, Run{
		X: m[4], Y: r.page.Height - m[5], Text: text, Size: size,
		End: m[4] + units/1000*st.size*math.Hypot(m[0], m[1]),
	})
}

// lines puts the runs of a page in reading order and joins the ones that are close to one another on a line.
func lines(runs []Run) []Run {
	sort.SliceStable(runs, func(i, j int) bool { return runs[i].Y < runs[j].Y })
	var rows [][]Run
	for _, r := range runs {
		if n := len(rows); n > 0 {
			first := rows[n-1][0]
			if math.Abs(r.Y-first.Y) <= 0.3*math.Max(1, math.Max(r.Size, first.Size)) {
				rows[n-1] = append(rows[n-1], r)
				continue
			}
		}
		rows = append(rows, []Run{r})
	}
	var out []Run
	for _, row := range rows {
		sort.SliceStable(row, func(i, j int) bool { return row[i].X < row[j].X })
		start := len(out)
		for _, r := range row {
			r.Y = row[0].Y
			if n := len(out); n > start {
				prev := &out[n-1]
				size := math.Max(1, math.Max(prev.Size, r.Size))
				// What follows within a word and a half is the same piece of text, with a space when it begins one
				// word further along; what is further off is another box of the page (a cell, a column).
				if gap := r.X - prev.End; gap < 0.6*size && gap > -0.5*size {
					if gap > 0.12*size && !strings.HasSuffix(prev.Text, " ") && !strings.HasPrefix(r.Text, " ") {
						prev.Text += " "
					}
					prev.Text += r.Text
					prev.End, prev.Size = r.End, size
					continue
				}
			}
			out = append(out, r)
		}
	}
	for i := range out {
		out[i].Text = strings.TrimSpace(out[i].Text)
	}
	return out
}

// form draws the content of a form XObject, which Skia uses for the groups that it has to composite.
func (r *reader) form(resources types.Dict, name string, ctm matrix, depth int) {
	xobjects := r.dict(resources["XObject"])
	if xobjects == nil {
		return
	}
	obj, ok := xobjects[name]
	if !ok {
		return
	}
	sd, _, err := r.ctx.DereferenceStreamDict(obj)
	if err != nil || sd == nil {
		return
	}
	if sub, _ := r.ctx.Dereference(sd.Dict["Subtype"]); sub != types.Name("Form") {
		return
	}
	if err := sd.DecodeWithLimit(maxStreamBytes); err != nil {
		return
	}
	m := matrix{1, 0, 0, 1, 0, 0}
	if arr, _ := r.ctx.DereferenceArray(sd.Dict["Matrix"]); len(arr) == 6 {
		if v, ok := numbers(r.numberList(arr), 6); ok {
			m = matrix(v)
		}
	}
	inner := resources
	if res := r.dict(sd.Dict["Resources"]); res != nil {
		inner = res
	}
	r.run(sd.Content, inner, m.times(ctm), depth+1)
}

func (r *reader) dict(o types.Object) types.Dict {
	if o == nil {
		return nil
	}
	d, err := r.ctx.DereferenceDict(o)
	if err != nil {
		return nil
	}
	return d
}

func (r *reader) numberList(a types.Array) []any {
	out := make([]any, 0, len(a))
	for _, o := range a {
		o, _ = r.ctx.Dereference(o)
		switch v := o.(type) {
		case types.Integer:
			out = append(out, float64(v.Value()))
		case types.Float:
			out = append(out, v.Value())
		}
	}
	return out
}

// font finds the font of the resources with that name.
func (r *reader) font(resources types.Dict, name string) *font {
	fonts := r.dict(resources["Font"])
	if fonts == nil {
		return nil
	}
	obj, ok := fonts[name]
	if !ok {
		return nil
	}
	key := name
	if ref, ok := obj.(types.IndirectRef); ok {
		key = "obj " + strconv.Itoa(ref.ObjectNumber.Value())
	}
	if c, ok := r.fonts[key]; ok {
		return c
	}
	f := &font{dw: 500, codeWidth: 1}
	if fd := r.dict(obj); fd != nil {
		if tu, ok := fd["ToUnicode"]; ok {
			if sd, _, err := r.ctx.DereferenceStreamDict(tu); err == nil && sd != nil && sd.DecodeWithLimit(maxStreamBytes) == nil {
				f.cmap = parseCMap(sd.Content)
			}
		}
		if sub, _ := r.ctx.Dereference(fd["Subtype"]); sub == types.Name("Type0") {
			f.codeWidth, f.dw, f.cid = 2, 1000, true
			if kids, _ := r.ctx.DereferenceArray(fd["DescendantFonts"]); len(kids) > 0 {
				if desc := r.dict(kids[0]); desc != nil {
					f.readCIDWidths(r, desc)
				}
			}
		} else {
			f.readWidths(r, fd)
		}
	}
	r.fonts[key] = f
	return f
}

// font is what is known of a font to read the text it draws: the map from codes to text, and the widths of its glyphs.
type font struct {
	cmap      *cmap
	codeWidth int // bytes in a code
	cid       bool
	dw        float64 // the width of a glyph that has none of its own, in thousandths of the size
	w         map[uint32]float64
	first     int
	widths    []float64
}

// decode turns the codes of a string into text, and tells how wide it is, in thousandths of the size of the font.
func (f *font) decode(s []byte) (string, float64) {
	if f == nil {
		return string(latin1(s)), 500 * float64(len(s))
	}
	if f.cmap == nil || f.cmap.text == nil {
		var b strings.Builder
		var w float64
		for i := 0; i+f.codeWidth <= len(s); i += f.codeWidth {
			var code uint32
			for _, x := range s[i : i+f.codeWidth] {
				code = code<<8 | uint32(x)
			}
			b.WriteRune(rune(code))
			w += f.advance(code)
		}
		return b.String(), w
	}
	var b strings.Builder
	var w float64
	step := f.codeWidth
	if f.cmap.width > step {
		step = f.cmap.width
	}
	for i := 0; i+step <= len(s); i += step {
		var code uint32
		for _, x := range s[i : i+step] {
			code = code<<8 | uint32(x)
		}
		if t, ok := f.cmap.text[code]; ok {
			b.WriteString(t)
		} else {
			b.WriteRune('\uFFFD')
		}
		w += f.advance(code)
	}
	return b.String(), w
}

func (f *font) advance(code uint32) float64 {
	if f.cid {
		if w, ok := f.w[code]; ok {
			return w
		}
		return f.dw
	}
	if i := int(code) - f.first; i >= 0 && i < len(f.widths) {
		return f.widths[i]
	}
	return f.dw
}

// readCIDWidths reads DW and W of a CIDFont: W is a list of "first [w1 w2 ...]" and "first last w" entries.
func (f *font) readCIDWidths(r *reader, desc types.Dict) {
	if dw, ok := r.number(desc["DW"]); ok {
		f.dw = dw
	}
	arr, _ := r.ctx.DereferenceArray(desc["W"])
	f.w = map[uint32]float64{}
	for i := 0; i+1 < len(arr); {
		first, ok := r.number(arr[i])
		if !ok {
			return
		}
		next, _ := r.ctx.Dereference(arr[i+1])
		if list, ok := next.(types.Array); ok {
			for k, o := range list {
				if w, ok := r.number(o); ok {
					f.w[uint32(first)+uint32(k)] = w
				}
			}
			i += 2
			continue
		}
		last, ok1 := r.number(next)
		if i+2 >= len(arr) || !ok1 {
			return
		}
		w, ok2 := r.number(arr[i+2])
		if ok2 && last-first < 65536 {
			for c := uint32(first); c <= uint32(last); c++ {
				f.w[c] = w
			}
		}
		i += 3
	}
}

// readWidths reads FirstChar and Widths of a simple font, and the width that its descriptor gives to the rest.
func (f *font) readWidths(r *reader, fd types.Dict) {
	if first, ok := r.number(fd["FirstChar"]); ok {
		f.first = int(first)
	}
	if list, _ := r.ctx.DereferenceArray(fd["Widths"]); list != nil {
		for _, o := range list {
			w, _ := r.number(o)
			f.widths = append(f.widths, w)
		}
	}
	if desc := r.dict(fd["FontDescriptor"]); desc != nil {
		if w, ok := r.number(desc["MissingWidth"]); ok {
			f.dw = w
		}
	}
}

// number reads a number of the document, which may be behind a reference.
func (r *reader) number(o types.Object) (float64, bool) {
	if o == nil {
		return 0, false
	}
	o, _ = r.ctx.Dereference(o)
	switch v := o.(type) {
	case types.Integer:
		return float64(v.Value()), true
	case types.Float:
		return v.Value(), true
	}
	return 0, false
}

// numbers returns the last n operands as numbers.
func numbers(args []any, n int) ([]float64, bool) {
	if len(args) < n {
		return nil, false
	}
	out := make([]float64, n)
	for i, a := range args[len(args)-n:] {
		f, ok := a.(float64)
		if !ok {
			return nil, false
		}
		out[i] = f
	}
	return out, true
}

// cmap is a ToUnicode map.
type cmap struct {
	// width is the number of bytes of a code.
	width int
	text  map[uint32]string
}

func latin1(b []byte) []rune {
	out := make([]rune, len(b))
	for i, x := range b {
		out[i] = rune(x)
	}
	return out
}

// parseCMap reads the bfchar and bfrange sections of a ToUnicode map.
func parseCMap(data []byte) *cmap {
	c := &cmap{text: map[uint32]string{}}
	lex := lexer{b: data}
	var operands []any
	for {
		tok, ok := lex.next()
		if !ok {
			break
		}
		if tok.kind != tokOperator {
			operands = append(operands, tok.value)
			continue
		}
		args := operands
		operands = nil
		switch tok.op {
		case "endbfchar":
			// <code> <text> pairs
			for i := 0; i+1 < len(args); i += 2 {
				src, ok1 := args[i].([]byte)
				dst, ok2 := args[i+1].([]byte)
				if ok1 && ok2 {
					c.put(src, uint32FromBytes(src), utf16Text(dst))
				}
			}
		case "endbfrange":
			// <low> <high> <text>, or <low> <high> [<text> <text> ...]
			for i := 0; i+2 < len(args); i += 3 {
				lo, ok1 := args[i].([]byte)
				hi, ok2 := args[i+1].([]byte)
				if !ok1 || !ok2 {
					continue
				}
				first, last := uint32FromBytes(lo), uint32FromBytes(hi)
				if last < first || last-first > 0xffff {
					continue
				}
				switch dst := args[i+2].(type) {
				case []byte:
					base := []rune(utf16Text(dst))
					for code := first; code <= last; code++ {
						t := append([]rune(nil), base...)
						if len(t) > 0 {
							t[len(t)-1] += rune(code - first) //nolint:gosec // the range is at most 0xffff long
						}
						c.put(lo, code, string(t))
					}
				case []any:
					for k, item := range dst {
						if b, ok := item.([]byte); ok && first+uint32(k) <= last {
							c.put(lo, first+uint32(k), utf16Text(b))
						}
					}
				}
			}
		}
	}
	return c
}

func (c *cmap) put(src []byte, code uint32, text string) {
	if len(src) > c.width {
		c.width = len(src)
	}
	c.text[code] = text
}

func uint32FromBytes(b []byte) uint32 {
	var v uint32
	for _, x := range b {
		v = v<<8 | uint32(x)
	}
	return v
}

// utf16Text reads the text of a destination of a ToUnicode map, which is written in UTF-16BE.
func utf16Text(b []byte) string {
	u := make([]uint16, 0, len(b)/2)
	for i := 0; i+1 < len(b); i += 2 {
		u = append(u, uint16(b[i])<<8|uint16(b[i+1]))
	}
	return string(utf16.Decode(u))
}
