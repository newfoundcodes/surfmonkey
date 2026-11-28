// Package pdfx post-processes PDF documents produced by the browser: it sets
// document metadata with an incremental update (so the bytes Chromium wrote
// are kept intact), merges documents and reports document information.
package pdfx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

// Metadata holds the document information entries that can be written.
// Empty fields are left as they are in the document.
type Metadata struct {
	Title        string            `json:"title,omitempty" doc:"Document title." example:"Quarterly report"`
	Author       string            `json:"author,omitempty" doc:"Author."`
	Subject      string            `json:"subject,omitempty" doc:"Subject."`
	Keywords     []string          `json:"keywords,omitempty" doc:"Keywords."`
	Creator      string            `json:"creator,omitempty" doc:"Application that created the original document."`
	Producer     string            `json:"producer,omitempty" doc:"Application that produced the PDF."`
	CreationDate *time.Time        `json:"creationDate,omitempty" doc:"Creation timestamp (RFC 3339)."`
	ModDate      *time.Time        `json:"modDate,omitempty" doc:"Modification timestamp (RFC 3339)."`
	Custom       map[string]string `json:"custom,omitempty" doc:"Additional Info dictionary entries. A key cannot be empty or hold control characters, spaces or any of /[]<>(){}%#; one that does is a 400. An empty value removes the entry." example:"{\"Department\":\"Finance\"}"`
}

// ErrInvalidMetadata is what Validate and SetMetadata wrap when an entry that the caller asked for cannot be written.
var ErrInvalidMetadata = errors.New("invalid metadata")

// validKey reports whether a custom entry can be written as a key of the Info dictionary: a name that is not empty
// and has no control character, no space and none of the characters that delimit a token of a PDF, because each of
// them ends the name early and leaves the rest of the entry to be read as something else. The bytes of a multi-byte
// character are all above 0x7f, so a name in any script passes.
func validKey(k string) bool {
	if k == "" {
		return false
	}
	for i := 0; i < len(k); i++ {
		if c := k[i]; c <= ' ' || c == 0x7f || strings.IndexByte("/[]<>(){}%#", c) >= 0 {
			return false
		}
	}
	return true
}

// Validate refuses the custom entries that cannot be written (the first of them, in key order), so that a caller
// hears of a key that is its own mistake before a document is printed for nothing.
func (m Metadata) Validate() error {
	keys := make([]string, 0, len(m.Custom))
	for k := range m.Custom {
		keys = append(keys, k)
	}
	sortStrings(keys)
	for _, k := range keys {
		if !validKey(strings.TrimSpace(k)) {
			return fmt.Errorf("%w: custom key %q must not be empty or hold control characters, spaces or any of /[]<>(){}%%#", ErrInvalidMetadata, k)
		}
	}
	return nil
}

// IsZero reports whether nothing would be written.
func (m Metadata) IsZero() bool {
	return m.Title == "" && m.Author == "" && m.Subject == "" && len(m.Keywords) == 0 && m.Creator == "" && m.Producer == "" && m.CreationDate == nil && m.ModDate == nil && len(m.Custom) == 0
}

// Info summarises a document.
type Info struct {
	Pages            int               `json:"pages" doc:"Number of pages."`
	Version          string            `json:"version" doc:"PDF version."`
	Title            string            `json:"title,omitempty" doc:"Title."`
	Author           string            `json:"author,omitempty" doc:"Author."`
	Subject          string            `json:"subject,omitempty" doc:"Subject."`
	Keywords         []string          `json:"keywords,omitempty" doc:"Keywords."`
	Creator          string            `json:"creator,omitempty" doc:"Creator."`
	Producer         string            `json:"producer,omitempty" doc:"Producer."`
	CreationDate     string            `json:"creationDate,omitempty" doc:"Creation date as stored (D:YYYYMMDDHHmmSS...)."`
	ModificationDate string            `json:"modDate,omitempty" doc:"Modification date as stored."`
	PageSizes        []PageSize        `json:"pageSizes,omitempty" doc:"Distinct page sizes in points."`
	Tagged           bool              `json:"tagged" doc:"Tagged (accessible) PDF."`
	Encrypted        bool              `json:"encrypted" doc:"Document is encrypted."`
	Outlines         bool              `json:"outlines" doc:"Document has bookmarks."`
	Form             bool              `json:"form" doc:"Document has an AcroForm."`
	XRefStreams      bool              `json:"xrefStreams" doc:"Uses cross reference streams."`
	Size             int               `json:"size" doc:"Size in bytes."`
	Properties       map[string]string `json:"properties,omitempty" doc:"Custom Info dictionary entries."`
}

// PageSize is a page dimension in points.
type PageSize struct {
	Width  float64 `json:"width" doc:"Width in points."`
	Height float64 `json:"height" doc:"Height in points."`
}

// conf returns a stateless pdfcpu configuration: nothing is read from or
// written to a configuration directory, which keeps the server free of
// side effects on the host.
func conf() *model.Configuration {
	c, err := api.LoadConfiguration(api.ConfigurationOptions{Mode: api.ConfigurationModeStateless})
	if err != nil || c == nil {
		c = model.NewStatelessConfiguration()
	}
	c.ValidationMode = model.ValidationRelaxed
	return c
}

// Describe returns information about a document.
func Describe(ctx context.Context, data []byte) (*Info, error) {
	if !bytes.HasPrefix(bytes.TrimLeft(data, "\r\n\t "), []byte("%PDF-")) {
		return nil, errors.New("not a PDF document")
	}
	pi, err := api.PDFInfo(ctx, bytes.NewReader(data), "", nil, false, conf())
	if err != nil {
		return nil, fmt.Errorf("read pdf: %w", err)
	}
	info := &Info{
		Pages: pi.PageCount, Version: pi.Version, Title: pi.Title, Author: pi.Author, Subject: pi.Subject, Keywords: pi.Keywords,
		Creator: pi.Creator, Producer: pi.Producer, CreationDate: pi.CreationDate, ModificationDate: pi.ModificationDate,
		Tagged: pi.Tagged, Encrypted: pi.Encrypted, Outlines: pi.Outlines, Form: pi.Form, XRefStreams: pi.UsingXRefStreams, Size: len(data),
		Properties: pi.Properties,
	}
	for d := range pi.PageDimensions {
		info.PageSizes = append(info.PageSizes, PageSize{Width: round2(d.Width), Height: round2(d.Height)})
	}
	return info, nil
}

func round2(f float64) float64 { return float64(int64(f*100+0.5)) / 100 }

// PageCount returns the number of pages.
func PageCount(ctx context.Context, data []byte) (int, error) {
	return api.PageCount(ctx, bytes.NewReader(data), conf())
}

// Merge concatenates documents in order.
func Merge(ctx context.Context, docs [][]byte) ([]byte, error) {
	if len(docs) == 0 {
		return nil, errors.New("no documents to merge")
	}
	if len(docs) == 1 {
		return docs[0], nil
	}
	readers := make([]io.ReadSeeker, 0, len(docs))
	for i, d := range docs {
		if !bytes.HasPrefix(bytes.TrimLeft(d, "\r\n\t "), []byte("%PDF-")) {
			return nil, fmt.Errorf("document %d is not a PDF", i)
		}
		readers = append(readers, bytes.NewReader(d))
	}
	var out bytes.Buffer
	if err := api.MergeRaw(ctx, readers, &out, false, conf()); err != nil {
		return nil, fmt.Errorf("merge: %w", err)
	}
	return out.Bytes(), nil
}

// SetMetadata rewrites the Info dictionary through an incremental update:
// the original bytes stay untouched and a new Info object, cross reference
// section and trailer are appended. Entries not present in m are kept.
func SetMetadata(data []byte, m Metadata) ([]byte, error) {
	if m.IsZero() {
		return data, nil
	}
	if err := m.Validate(); err != nil {
		return nil, err
	}
	tr, err := readTrailer(data)
	if err != nil {
		return nil, err
	}
	existing := map[string]string{}
	infoNum, infoGen := tr.infoNum, tr.infoGen
	if infoNum > 0 {
		if raw, ok := findObject(data, infoNum, infoGen); ok {
			existing = parseDictEntries(raw)
		}
	} else {
		infoNum, infoGen = tr.size, 0
	}
	set := func(key, val string) {
		if val != "" {
			existing[key] = encodeText(val)
		}
	}
	set("Title", m.Title)
	set("Author", m.Author)
	set("Subject", m.Subject)
	set("Creator", m.Creator)
	set("Producer", m.Producer)
	if len(m.Keywords) > 0 {
		existing["Keywords"] = encodeText(strings.Join(m.Keywords, ", "))
	}
	if m.CreationDate != nil {
		existing["CreationDate"] = encodeText(pdfDate(*m.CreationDate))
	}
	if m.ModDate != nil {
		existing["ModDate"] = encodeText(pdfDate(*m.ModDate))
	} else {
		existing["ModDate"] = encodeText(pdfDate(time.Now()))
	}
	for k, v := range m.Custom {
		k = strings.TrimSpace(k)
		if v == "" {
			delete(existing, k)
			continue
		}
		existing[k] = encodeText(v)
	}
	// Stable key order: standard keys first, then custom ones alphabetically.
	order := []string{"Title", "Author", "Subject", "Keywords", "Creator", "Producer", "CreationDate", "ModDate", "Trapped"}
	var keys []string
	seen := map[string]bool{}
	for _, k := range order {
		if _, ok := existing[k]; ok {
			keys = append(keys, k)
			seen[k] = true
		}
	}
	var custom []string
	for k := range existing {
		if !seen[k] {
			custom = append(custom, k)
		}
	}
	sortStrings(custom)
	keys = append(keys, custom...)

	var out bytes.Buffer
	out.Write(data)
	if !bytes.HasSuffix(data, []byte("\n")) && !bytes.HasSuffix(data, []byte("\r")) {
		out.WriteByte('\n')
	}
	infoOffset := out.Len()
	fmt.Fprintf(&out, "%d %d obj\n<<", infoNum, infoGen)
	for _, k := range keys {
		fmt.Fprintf(&out, "\n/%s %s", k, existing[k])
	}
	out.WriteString(">>\nendobj\n")

	newSize := tr.size
	if infoNum >= newSize {
		newSize = infoNum + 1
	}
	trailerEntries := func(size int, extra string) string {
		var b strings.Builder
		fmt.Fprintf(&b, "/Size %d\n/Root %s\n/Info %d %d R", size, tr.root, infoNum, infoGen)
		if tr.id != "" {
			fmt.Fprintf(&b, "\n/ID %s", tr.id)
		}
		fmt.Fprintf(&b, "\n/Prev %d", tr.startxref)
		b.WriteString(extra)
		return b.String()
	}
	if tr.stream {
		xrefNum := newSize
		newSize++
		xrefOffset := out.Len()
		// W [1 4 2]: type, offset, generation.
		var body bytes.Buffer
		writeEntry := func(offset int64, gen int) {
			body.WriteByte(1)
			body.Write([]byte{byte(offset >> 24 & 0xff), byte(offset >> 16 & 0xff), byte(offset >> 8 & 0xff), byte(offset & 0xff)})
			body.Write([]byte{byte(gen >> 8 & 0xff), byte(gen & 0xff)})
		}
		writeEntry(int64(infoOffset), infoGen)
		writeEntry(int64(xrefOffset), 0)
		fmt.Fprintf(&out, "%d 0 obj\n<</Type /XRef\n%s\n/W [1 4 2]\n/Index [%d 1 %d 1]\n/Length %d>>\nstream\n", xrefNum, trailerEntries(newSize, ""), infoNum, xrefNum, body.Len())
		out.Write(body.Bytes())
		out.WriteString("\nendstream\nendobj\n")
		fmt.Fprintf(&out, "startxref\n%d\n%%%%EOF\n", xrefOffset)
		return out.Bytes(), nil
	}
	xrefOffset := out.Len()
	fmt.Fprintf(&out, "xref\n%d 1\n%010d %05d n \ntrailer\n<<%s>>\nstartxref\n%d\n%%%%EOF\n", infoNum, infoOffset, infoGen, trailerEntries(newSize, ""), xrefOffset)
	return out.Bytes(), nil
}

type trailer struct {
	startxref int64
	size      int
	root      string
	infoNum   int
	infoGen   int
	id        string
	stream    bool
}

var (
	reStartxref = regexp.MustCompile(`startxref\s+(\d+)\s*%%EOF\s*$`)
	reRef       = regexp.MustCompile(`^\s*(\d+)\s+(\d+)\s+R`)
)

// readTrailer locates the last cross reference section and its trailer
// dictionary (classic table or xref stream).
func readTrailer(data []byte) (*trailer, error) {
	tail := data
	if len(tail) > 2048 {
		tail = tail[len(tail)-2048:]
	}
	m := reStartxref.FindSubmatch(bytes.TrimRight(tail, "\r\n\t \x00"))
	if m == nil {
		return nil, errors.New("startxref not found; is this a PDF?")
	}
	off, err := strconv.ParseInt(string(m[1]), 10, 64)
	if err != nil || off <= 0 || off >= int64(len(data)) {
		return nil, errors.New("invalid startxref offset")
	}
	tr := &trailer{startxref: off}
	rest := data[off:]
	var dict []byte
	if bytes.HasPrefix(bytes.TrimLeft(rest, "\r\n\t "), []byte("xref")) {
		i := bytes.Index(rest, []byte("trailer"))
		if i < 0 {
			return nil, errors.New("trailer not found")
		}
		dict = extractDict(rest[i+len("trailer"):])
	} else {
		tr.stream = true
		dict = extractDict(rest)
	}
	if dict == nil {
		return nil, errors.New("trailer dictionary not found")
	}
	entries := parseDictEntries(dict)
	if v, ok := entries["Size"]; ok {
		tr.size, _ = strconv.Atoi(strings.TrimSpace(v))
	}
	if tr.size <= 0 {
		return nil, errors.New("trailer has no /Size")
	}
	root, ok := entries["Root"]
	if !ok || !reRef.MatchString(root) {
		return nil, errors.New("trailer has no /Root reference")
	}
	tr.root = strings.TrimSpace(root)
	if info, ok := entries["Info"]; ok {
		if mm := reRef.FindStringSubmatch(info); mm != nil {
			tr.infoNum, _ = strconv.Atoi(mm[1])
			tr.infoGen, _ = strconv.Atoi(mm[2])
		}
	}
	if id, ok := entries["ID"]; ok {
		tr.id = strings.TrimSpace(id)
	}
	return tr, nil
}

// extractDict returns the first balanced << ... >> in b, including the
// delimiters, honouring strings so that ">>" inside them is skipped.
func extractDict(b []byte) []byte {
	start := bytes.Index(b, []byte("<<"))
	if start < 0 {
		return nil
	}
	depth := 0
	i := start
	for i < len(b) {
		switch {
		case b[i] == '(':
			i = skipLiteralString(b, i)
			continue
		case i+1 < len(b) && b[i] == '<' && b[i+1] == '<':
			depth++
			i += 2
			continue
		case i+1 < len(b) && b[i] == '>' && b[i+1] == '>':
			depth--
			i += 2
			if depth == 0 {
				return b[start:i]
			}
			continue
		case b[i] == '<':
			// hex string
			j := bytes.IndexByte(b[i:], '>')
			if j < 0 {
				return nil
			}
			i += j + 1
			continue
		case b[i] == '%':
			j := bytes.IndexAny(b[i:], "\r\n")
			if j < 0 {
				return nil
			}
			i += j
			continue
		}
		i++
	}
	return nil
}

// skipLiteralString returns the index after the literal string starting at i.
func skipLiteralString(b []byte, i int) int {
	depth := 0
	for i < len(b) {
		switch b[i] {
		case '\\':
			i += 2
			continue
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i + 1
			}
		}
		i++
	}
	return i
}

// parseDictEntries splits the top level entries of a dictionary into raw
// key/value strings. Values keep their PDF syntax.
func parseDictEntries(dict []byte) map[string]string {
	out := map[string]string{}
	b := bytes.TrimSpace(dict)
	if bytes.HasPrefix(b, []byte("<<")) {
		b = b[2:]
	}
	if bytes.HasSuffix(b, []byte(">>")) {
		b = b[:len(b)-2]
	}
	i := 0
	skipWS := func() {
		for i < len(b) && (b[i] == ' ' || b[i] == '\n' || b[i] == '\r' || b[i] == '\t' || b[i] == '\f' || b[i] == 0) {
			i++
		}
	}
	readToken := func() string {
		skipWS()
		if i >= len(b) {
			return ""
		}
		start := i
		switch {
		case b[i] == '(':
			i = skipLiteralString(b, i)
		case i+1 < len(b) && b[i] == '<' && b[i+1] == '<':
			d := extractDict(b[i:])
			if d == nil {
				i = len(b)
			} else {
				i += len(d)
			}
		case b[i] == '<':
			j := bytes.IndexByte(b[i:], '>')
			if j < 0 {
				i = len(b)
			} else {
				i += j + 1
			}
		case b[i] == '[':
			depth := 0
			for i < len(b) {
				if b[i] == '(' {
					i = skipLiteralString(b, i)
					continue
				}
				if b[i] == '[' {
					depth++
				} else if b[i] == ']' {
					depth--
					if depth == 0 {
						i++
						break
					}
				}
				i++
			}
		case b[i] == '/':
			i++
			for i < len(b) && !isDelimiter(b[i]) {
				i++
			}
		default:
			for i < len(b) && !isDelimiter(b[i]) {
				i++
			}
			// Indirect references span three tokens: "n g R".
			save := i
			skipWS()
			j := i
			for j < len(b) && b[j] >= '0' && b[j] <= '9' {
				j++
			}
			if j > i && j < len(b) {
				k := j
				for k < len(b) && (b[k] == ' ' || b[k] == '\n' || b[k] == '\r' || b[k] == '\t') {
					k++
				}
				if k < len(b) && b[k] == 'R' && (k+1 == len(b) || isDelimiter(b[k+1])) && isNumber(b[start:save]) {
					i = k + 1
				} else {
					i = save
				}
			} else {
				i = save
			}
		}
		return string(b[start:i])
	}
	for {
		key := readToken()
		if key == "" {
			break
		}
		if !strings.HasPrefix(key, "/") {
			continue
		}
		val := readToken()
		if val == "" {
			break
		}
		out[key[1:]] = val
	}
	return out
}

func isDelimiter(c byte) bool {
	switch c {
	case ' ', '\n', '\r', '\t', '\f', 0, '(', ')', '<', '>', '[', ']', '{', '}', '/', '%':
		return true
	}
	return false
}

func isNumber(b []byte) bool {
	b = bytes.TrimSpace(b)
	if len(b) == 0 {
		return false
	}
	for _, c := range b {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// findObject returns the dictionary of "num gen obj" (last definition wins).
func findObject(data []byte, num, gen int) ([]byte, bool) {
	needle := []byte(fmt.Sprintf("%d %d obj", num, gen))
	idx := -1
	for pos := 0; ; {
		j := bytes.Index(data[pos:], needle)
		if j < 0 {
			break
		}
		at := pos + j
		// Must start a token: preceded by whitespace or start of file.
		if at == 0 || isDelimiter(data[at-1]) {
			idx = at
		}
		pos = at + len(needle)
	}
	if idx < 0 {
		return nil, false
	}
	d := extractDict(data[idx+len(needle):])
	if d == nil {
		return nil, false
	}
	// Reject when the dictionary belongs to a later object (no dict before endobj).
	end := bytes.Index(data[idx:], []byte("endobj"))
	if end >= 0 && idx+len(needle)+bytes.Index(data[idx+len(needle):], d) > idx+end {
		return nil, false
	}
	return d, true
}

// encodeText renders a PDF text string: a literal string when the text is
// ASCII, otherwise a UTF-16BE hex string with a byte order mark.
func encodeText(s string) string {
	ascii := true
	for _, r := range s {
		if r > 126 || (r < 32 && r != '\n' && r != '\r' && r != '\t') {
			ascii = false
			break
		}
	}
	if ascii {
		var b strings.Builder
		b.WriteByte('(')
		for _, r := range s {
			switch r {
			case '(', ')', '\\':
				b.WriteByte('\\')
				b.WriteRune(r)
			case '\n':
				b.WriteString(`\n`)
			case '\r':
				b.WriteString(`\r`)
			case '\t':
				b.WriteString(`\t`)
			default:
				b.WriteRune(r)
			}
		}
		b.WriteByte(')')
		return b.String()
	}
	units := utf16.Encode([]rune(s))
	var b strings.Builder
	b.WriteString("<FEFF")
	for _, u := range units {
		fmt.Fprintf(&b, "%04X", u)
	}
	b.WriteByte('>')
	return b.String()
}

// pdfDate formats a time as D:YYYYMMDDHHmmSSOHH'mm'.
func pdfDate(t time.Time) string {
	_, offset := t.Zone()
	sign := '+'
	if offset < 0 {
		sign = '-'
		offset = -offset
	}
	if offset == 0 {
		return t.Format("D:20060102150405") + "Z00'00'"
	}
	return fmt.Sprintf("%s%c%02d'%02d'", t.Format("D:20060102150405"), sign, offset/3600, (offset%3600)/60)
}

func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}
