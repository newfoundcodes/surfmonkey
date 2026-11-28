package pdfx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// minimalPDF builds a one page PDF with a classic xref table, mimicking what
// Chromium writes.
func minimalPDF(withInfo bool) []byte {
	var b bytes.Buffer
	offsets := map[int]int{}
	obj := func(n int, body string) {
		offsets[n] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", n, body)
	}
	b.WriteString("%PDF-1.4\n")
	if withInfo {
		obj(1, "<</Creator (Chromium)\n/Producer (Skia/PDF m158)\n/CreationDate (D:20261119115220+00'00')>>")
	}
	obj(2, "<</Type /Catalog /Pages 3 0 R>>")
	obj(3, "<</Type /Pages /Kids [4 0 R] /Count 1>>")
	obj(4, "<</Type /Page /Parent 3 0 R /MediaBox [0 0 595 842] /Contents 5 0 R>>")
	obj(5, "<</Length 0>>\nstream\n\nendstream")
	size := 6
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", size)
	for n := 1; n < size; n++ {
		if off, ok := offsets[n]; ok {
			fmt.Fprintf(&b, "%010d 00000 n \n", off)
		} else {
			b.WriteString("0000000000 65535 f \n")
		}
	}
	fmt.Fprintf(&b, "trailer\n<</Size %d\n/Root 2 0 R", size)
	if withInfo {
		b.WriteString("\n/Info 1 0 R")
	}
	b.WriteString("\n/ID [<0102> <0304>]>>\n")
	fmt.Fprintf(&b, "startxref\n%d\n%%%%EOF\n", xref)
	return b.Bytes()
}

func TestSetMetadataClassic(t *testing.T) {
	ctx := context.Background()
	src := minimalPDF(true)
	created := time.Date(2026, 11, 15, 20, 0, 0, 0, time.FixedZone("PHT", 8*3600))
	out, err := SetMetadata(src, Metadata{Title: "Quarterly report", Author: "Nathanne Isip", Subject: "Résumé ✓", Keywords: []string{"a", "b c"}, CreationDate: &created, Custom: map[string]string{"Department": "Finance"}})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(out, src) {
		t.Fatal("original bytes were modified")
	}
	tail := string(out[len(src):])
	for _, want := range []string{"1 0 obj", "/Title (Quarterly report)", "/Author (Nathanne Isip)", "/Subject <FEFF", "/Keywords (a, b c)", "/Creator (Chromium)", "/Producer (Skia/PDF m158)", "/CreationDate (D:20261115200000+08'00')", "/ModDate (D:", "/Department (Finance)", "/Prev ", "/ID [<0102> <0304>]", "xref\n1 1\n"} {
		if !strings.Contains(tail, want) {
			t.Errorf("missing %q in update:\n%s", want, tail)
		}
	}
	info, err := Describe(ctx, out)
	if err != nil {
		t.Fatalf("describe: %v", err)
	}
	if info.Title != "Quarterly report" || info.Author != "Nathanne Isip" || info.Subject != "Résumé ✓" || info.Pages != 1 || info.Creator != "Chromium" {
		t.Fatalf("info after update: %+v", info)
	}
	if len(info.Keywords) != 2 || info.Properties["Department"] != "Finance" {
		t.Fatalf("keywords/properties: %+v %+v", info.Keywords, info.Properties)
	}
	// Second update layers on the first.
	out2, err := SetMetadata(out, Metadata{Author: "Someone Else"})
	if err != nil {
		t.Fatal(err)
	}
	info2, err := Describe(ctx, out2)
	if err != nil {
		t.Fatal(err)
	}
	if info2.Author != "Someone Else" || info2.Title != "Quarterly report" {
		t.Fatalf("second update: %+v", info2)
	}
}

// A custom entry whose key cannot be written is the mistake of whoever asked for it. It is refused with an error that
// says so and names the key, before anything is appended to the document, and the keys of every script are fine.
func TestCustomKeysThatCannotBeWrittenAreRefused(t *testing.T) {
	for _, k := range []string{"Department", "A-b_c.d", "x", "Département", "部署", "  padded  "} {
		if err := (Metadata{Custom: map[string]string{k: "v"}}).Validate(); err != nil {
			t.Errorf("key %q should be accepted: %v", k, err)
		}
	}
	src := minimalPDF(true)
	for _, k := range []string{"", "   ", "two words", "a/b", "a[b", "a]b", "a<b", "a>b", "a(b", "a)b", "a{b", "a}b", "a%b", "a#b", "a\tb", "a\nb", "a\x00b", "a\x7fb", "\u0001"} {
		m := Metadata{Title: "t", Custom: map[string]string{"Fine": "v", k: "v"}}
		err := m.Validate()
		if !errors.Is(err, ErrInvalidMetadata) || !strings.Contains(err.Error(), fmt.Sprintf("%q", k)) {
			t.Errorf("key %q should be refused by Validate with an error that names it, got %v", k, err)
		}
		if out, err := SetMetadata(src, m); !errors.Is(err, ErrInvalidMetadata) || out != nil {
			t.Errorf("SetMetadata with the key %q should refuse it and write nothing, got %v and %d bytes", k, err, len(out))
		}
	}
}

func TestSetMetadataWithoutInfo(t *testing.T) {
	src := minimalPDF(false)
	out, err := SetMetadata(src, Metadata{Title: "New"})
	if err != nil {
		t.Fatal(err)
	}
	tail := string(out[len(src):])
	if !strings.Contains(tail, "6 0 obj") || !strings.Contains(tail, "/Size 7") || !strings.Contains(tail, "/Info 6 0 R") {
		t.Fatalf("new info object expected:\n%s", tail)
	}
	info, err := Describe(context.Background(), out)
	if err != nil || info.Title != "New" {
		t.Fatalf("describe: %+v %v", info, err)
	}
}

func TestMergeAndXRefStreamUpdate(t *testing.T) {
	ctx := context.Background()
	merged, err := Merge(ctx, [][]byte{minimalPDF(true), minimalPDF(false), minimalPDF(true)})
	if err != nil {
		t.Fatal(err)
	}
	n, err := PageCount(ctx, merged)
	if err != nil || n != 3 {
		t.Fatalf("pages %d %v", n, err)
	}
	info, err := Describe(ctx, merged)
	if err != nil {
		t.Fatal(err)
	}
	out, err := SetMetadata(merged, Metadata{Title: "Merged", Producer: "Surfmonkey"})
	if err != nil {
		t.Fatalf("update merged: %v", err)
	}
	if info.XRefStreams && !strings.Contains(string(out[len(merged):]), "/Type /XRef") {
		t.Fatal("expected an xref stream update on an xref stream document")
	}
	after, err := Describe(ctx, out)
	if err != nil {
		t.Fatalf("describe updated merge: %v", err)
	}
	if after.Title != "Merged" || after.Producer != "Surfmonkey" || after.Pages != 3 {
		t.Fatalf("merged metadata: %+v", after)
	}
	if _, err := SetMetadata([]byte("not a pdf"), Metadata{Title: "x"}); err == nil {
		t.Fatal("expected an error for junk input")
	}
	if _, err := Describe(ctx, []byte("junk")); err == nil {
		t.Fatal("expected an error describing junk")
	}
}

func TestEncodeText(t *testing.T) {
	if got := encodeText(`a(b)\c`); got != `(a\(b\)\\c)` {
		t.Fatalf("escape: %s", got)
	}
	if got := encodeText("é"); got != "<FEFF00E9>" {
		t.Fatalf("utf16: %s", got)
	}
	if got := pdfDate(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)); got != "D:20260102030405Z00'00'" {
		t.Fatalf("date: %s", got)
	}
}
