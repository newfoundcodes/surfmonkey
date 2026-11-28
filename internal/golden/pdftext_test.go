package golden

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

// toUnicode maps the codes of the font of the tests to text, in the three ways that a CMap does: pairs, a range that
// counts up from a first character, and a range that lists them.
const toUnicode = `/CIDInit /ProcSet findresource begin
12 dict begin
begincmap
/CMapName /Adobe-Identity-UCS def
/CMapType 2 def
1 begincodespacerange
<0000> <ffff>
endcodespacerange
3 beginbfchar
<0001> <0048>
<0002> <0065>
<0005> <006f>
endbfchar
1 beginbfrange
<0003> <0004> <006c>
endbfrange
1 beginbfrange
<0006> <0007> [<0057> <0021>]
endbfrange
endcmap
CMapName currentdict /CMap defineresource pop
end
end`

// pdfOf writes a document of the objects, numbered from 1, with the table of their offsets.
func pdfOf(objects []string) []byte {
	var b bytes.Buffer
	b.WriteString("%PDF-1.7\n")
	offsets := make([]int, len(objects))
	for i, o := range objects {
		offsets[i] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for _, off := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xref)
	return b.Bytes()
}

func stream(dict, body string) string {
	return fmt.Sprintf("<< %s /Length %d >>\nstream\n%s\nendstream", dict, len(body), body)
}

// A page the way the printing of a browser writes it: the page is turned upside down once, and the text is placed with a
// text matrix that turns it back; the codes of the strings are the glyphs of a font that has a ToUnicode map.
func TestPDFTextReadsWhatThePagesDrawWhereTheyDrawIt(t *testing.T) {
	page1 := strings.Join([]string{
		"q 1 0 0 -1 0 842 cm",
		"BT /F1 12 Tf 1 0 0 -1 72 96 Tm <00010002000300030005> Tj ET",
		"BT /F1 12 Tf 1 0 0 -1 72 120 Tm [<0001> -250 <0005> -20 <0006>] TJ ET",
		"BT /F2 10 Tf 1 0 0 -1 300 120 Tm (Plain \\(text\\) \\101\\\n) Tj ET",
		"BT /F1 12 Tf 1 0 0 -1 72 200 Tm <0007> Tj ET",
		"q 1 0 0 1 10 0 cm BT /F2 9 Tf 1 0 0 -1 0 300 Tm (inside a pair) Tj ET Q",
		"BT /F2 9 Tf 1 0 0 -1 0 330 Tm (after the pair) Tj ET",
		"% a comment (not text)",
		// What one word is drawn in three pieces, and what is drawn far off on the same line.
		"BT /F2 10 Tf 1 0 0 -1 100 500 Tm (Wor) Tj ET",
		"BT /F2 10 Tf 1 0 0 -1 115 500 Tm (ld) Tj ET",
		"BT /F2 10 Tf 1 0 0 -1 130 500 Tm (again) Tj ET",
		"BT /F2 10 Tf 1 0 0 -1 300 500 Tm (apart) Tj ET",
		"BI /W 1 /H 1 /CS /G /BPC 8 ID \x00EI\x01 EI",
		"BT /F2 9 Tf 14 TL 1 0 0 -1 72 400 Tm (first) Tj T* (second) Tj ET",
		"Q",
		"/Fm1 Do",
	}, "\n")
	form := "BT /F1 12 Tf 1 0 0 1 0 0 Tm <0001> Tj ET"
	doc := pdfOf([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595.28 842] /Contents 4 0 R /Resources << /Font << /F1 5 0 R /F2 7 0 R >> /XObject << /Fm1 8 0 R >> >> >>",
		stream("", page1),
		"<< /Type /Font /Subtype /Type0 /BaseFont /Fixture /Encoding /Identity-H /DescendantFonts [<< /Type /Font /Subtype /CIDFontType2 /BaseFont /Fixture /DW 600 /W [1 [700 500]] /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> /FontDescriptor 9 0 R >>] /ToUnicode 6 0 R >>",
		stream("", toUnicode),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
		stream("/Type /XObject /Subtype /Form /BBox [0 0 595 842] /Matrix [1 0 0 1 10 20]", form),
		"<< /Type /FontDescriptor /FontName /Fixture /Flags 4 /FontBBox [0 0 1000 1000] /ItalicAngle 0 /Ascent 900 /Descent -200 /CapHeight 700 /StemV 80 >>",
	})
	got, err := PDFText(doc)
	if err != nil {
		t.Fatal(err)
	}
	// The runs are in reading order, from the top down.
	want := strings.Join([]string{
		"pages 1",
		"",
		"page 1 595.28x842",
		"(72,96) Hello",
		"(72,120) H oW",
		"(300,120) Plain (text) A",
		"(72,200) !",
		"(10,300) inside a pair",
		"(0,330) after the pair",
		"(72,400) first",
		"(72,414) second",
		"(100,500) World again",
		"(300,500) apart",
		"(10,822) H",
		"",
	}, "\n")
	if got.String() != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got.String(), want)
	}
}

func TestPlainTextJoinsTheRunsOfALineAndLeavesOutWhereTheyAre(t *testing.T) {
	text := Text{Pages: []Page{{Width: 100, Height: 200, Runs: []Run{
		{X: 10, Y: 20, Text: "Page 1"},
		{X: 50, Y: 20, Text: "of 3"},
		{X: 10, Y: 60, Text: "  body  "},
		{X: 80, Y: 60, Text: "cell"},
	}}}}
	want := "pages 1\n\npage 1 100x200\nPage 1 of 3\nbody cell\n"
	if got := text.Plain(); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestPDFTextRefusesWhatIsNoPDF(t *testing.T) {
	if _, err := PDFText([]byte("not a pdf")); err == nil {
		t.Fatal("a text was read as a pdf")
	}
}

func TestACMapReadsPairsAndBothFormsOfRange(t *testing.T) {
	c := parseCMap([]byte(toUnicode))
	if c.width != 2 {
		t.Fatalf("the codes are 2 bytes: %d", c.width)
	}
	f := &font{cmap: c, codeWidth: 2, cid: true, dw: 600, w: map[uint32]float64{1: 700}}
	text, width := f.decode([]byte{0, 1, 0, 3, 0, 4, 0, 6, 0, 7, 0x12, 0x34})
	if text != "Hlm"+"W!"+"\uFFFD" || width != 700+5*600 {
		t.Fatalf("decoded as %q, %v wide", text, width)
	}
	simple := &font{dw: 500, codeWidth: 1, first: 65, widths: []float64{700, 710}}
	if text, width := simple.decode([]byte("ABC\xe9")); text != "ABC\u00e9" || width != 700+710+500+500 {
		t.Fatalf("a font without a map is read as Latin-1: %q %v", text, width)
	}
}

// A browser starts a new piece of text where the font kerns, and for each word of a header: the pieces that are close
// to one another are the text of one line, and the ones that are not are other boxes of the page.
func TestThePiecesOfALineAreJoinedByTheirDistance(t *testing.T) {
	got := lines([]Run{
		{X: 300, Y: 100.4, Size: 10, End: 330, Text: "right"},
		{X: 53, Y: 100, Size: 10, End: 100, Text: "ieldnotes"},
		{X: 48, Y: 100.2, Size: 10, End: 53, Text: "F"},
		{X: 104, Y: 100, Size: 10, End: 128, Text: "survey"},
		{X: 128, Y: 100, Size: 10, End: 140, Text: " office"},
		{X: 48, Y: 120, Size: 10, End: 60, Text: "next line"},
	})
	want := []string{"(48,100) Fieldnotes survey office", "(300,100) right", "(48,120) next line"}
	have := make([]string, 0, len(got))
	for _, r := range got {
		have = append(have, fmt.Sprintf("(%d,%d) %s", int(r.X), int(r.Y), r.Text))
	}
	if strings.Join(have, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got:\n%s\nwant:\n%s", strings.Join(have, "\n"), strings.Join(want, "\n"))
	}
}

func TestTheLexerReadsTheTokensOfAContentStream(t *testing.T) {
	l := lexer{b: []byte("/Name#20x 12.5 -3 (a\\(b\\)c (nested) \\053) <48 6> [1 (x) [2]] << /K (v) /D << /E 1 >> >> Tj % c\n'")}
	var got []string
	for {
		tok, ok := l.next()
		if !ok {
			break
		}
		if tok.kind == tokOperator {
			got = append(got, "op:"+tok.op)
			continue
		}
		got = append(got, fmt.Sprintf("%T:%v", tok.value, tok.value))
	}
	want := []string{"types.Name:Name x", "float64:12.5", "float64:-3", "[]uint8:[97 40 98 41 99 32 40 110 101 115 116 101 100 41 32 43]", "[]uint8:[72 96]", "[]interface {}:[1 [120] [2]]", "struct {}:{}", "op:Tj", "op:'"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
