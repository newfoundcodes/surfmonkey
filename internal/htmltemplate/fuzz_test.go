package htmltemplate

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/html"
)

// shape is the markup of a document without its text: the tags, with the names of their attributes, and the
// comments, in order. What data does to a document it does to its text and to the values of its attributes; it
// adds a tag, or an attribute, only if it breaks out of where it was put.
func shape(doc string) []string {
	var out []string
	z := html.NewTokenizer(strings.NewReader(doc))
	for {
		switch tt := z.Next(); tt {
		case html.ErrorToken:
			return out
		case html.StartTagToken, html.SelfClosingTagToken, html.EndTagToken:
			name, more := z.TagName()
			desc := tt.String() + " " + string(name)
			for more {
				var key []byte
				key, _, more = z.TagAttr()
				desc += " " + string(key)
			}
			out = append(out, desc)
		case html.CommentToken, html.DoctypeToken:
			out = append(out, tt.String())
		}
	}
}

// FuzzRender renders whatever it is given and holds the rendering to what the package promises: it ends, within
// its budget of time and memory, with output no larger than the limit, whatever the template and the data.
func FuzzRender(f *testing.F) {
	big := `"` + strings.Repeat("x", 1000) + `"`
	for _, seed := range []struct {
		src, data string
		strict    bool
	}{
		{`<h1>Invoice {{ .number }}</h1><table>{{ range .items }}<tr><td>{{ .sku }}</td><td>{{ money "€" .price }}</td></tr>{{ end }}</table>`,
			`{"number": 42, "items": [{"sku": "A-1", "price": 12.5}, {"sku": "<b>", "price": 3}]}`, true},
		{`{{ .missing.deeper }}`, `{}`, true},
		{`{{ .missing.deeper }}`, `{}`, false},
		{`{{ define "t" }}{{ . }}{{ end }}{{ template "t" .a }}{{ template "t" .b }}`, `{"a": "<", "b": [1, 2]}`, false},
		{`{{ range $i, $e := .l }}{{ if gt $i 0 }}, {{ end }}{{ $e | upper | truncate 3 }}{{ end }}`, `{"l": ["alpha", "beta", "gamma"]}`, false},
		{`{{ repeat 10000 (repeat 10000 (repeat 10000 "ab")) }}`, `null`, false},
		{`{{ $a := repeat 10000 (repeat 800 "x") }}{{ $b := repeat 10000 (repeat 800 "x") }}{{ $c := repeat 10000 (repeat 800 "x") }}`, `{}`, false},
		{`{{ range seq 100000 }}{{ range seq 100000 }}{{ end }}{{ end }}`, `{}`, false},
		{`{{ define "a" }}{{ template "a" . }}{{ end }}{{ template "a" . }}`, `{}`, false},
		{`{{ define "a" }}{{ if . }}{{ template "a" (sub . 1) }}{{ template "a" (sub . 1) }}{{ end }}{{ end }}{{ template "a" 60 }}`, `{}`, false},
		{`{{ printf "%99999999d" 1 }}{{ printf "%*d" 5 1 }}`, `{}`, false},
		{`{{ replace .s "" .s }}{{ join .s (seq 10) }}`, `{"s": ` + big + `}`, false},
		{`{{ html .s .s .s .s }}{{ print .s .s .s }}{{ urlquery .s .s }}`, `{"s": ` + big + `}`, false},
		{`{{ json . }}{{ keys . | len }}{{ dict "a" 1 "b" | json }}{{ slice .l 1 }}{{ first .l }}{{ last .l }}`, `{"l": [1, 2, 3], "s": "x"}`, false},
		{`{{ date "long" .t }}{{ date "2006" .u }}{{ parseDate "" .t }}{{ duration .u }}{{ now | date "date" }}`, `{"t": "2026-11-26T10:00:00Z", "u": 1790000000000}`, false},
		{`{{ number 2 .n }}{{ money "$" .n }}{{ percent .n }}{{ round 2 .n }}{{ int .n }}{{ div .n 0 }}{{ mod 5 0 }}`, `{"n": -1234567.891}`, false},
		{`{{ ternary true 1 2 }}{{ default "d" .none }}{{ coalesce .none "" "c" }}{{ nl2br .t }}{{ title .t }}{{ safeHTML .t }}{{ .t | safeJS }}`, `{"t": "a\nb <i>c</i>"}`, false},
		{`<script>var d = {{ .d | json }};</script><a href="{{ .u }}" onclick="f({{ .u }})" style="color: {{ .u }}">x</a>`, `{"d": {"a": [1, "</script>"]}, "u": "javascript:alert(1)"}`, false},
		{`{{ }`, `{}`, false},
		{`{{ range }}{{ end }}`, `{}`, false},
		{`{{ break }}`, `{}`, false},
		{`{{ range .l }}{{ if . }}{{ break }}{{ else }}{{ continue }}{{ end }}{{ end }}`, `{"l": [0, 1, 2]}`, false},
		{`{{ __step -5 }}{{ __args nil 1 }}`, `{}`, false},
	} {
		f.Add(seed.src, seed.data, seed.strict)
	}
	f.Fuzz(func(t *testing.T, src, data string, strict bool) {
		if len(src) > 1<<14 || len(data) > 1<<14 {
			t.Skip("a longer input explores nothing the shorter ones do not")
		}
		opts := Options{Strict: strict, MaxOutput: 1 << 20, MaxSteps: 100_000, MaxBuilt: 16 << 20}
		type result struct {
			out string
			err error
		}
		done := make(chan result, 1)
		before := allocated()
		go func() {
			out, err := Render(src, json.RawMessage(data), opts)
			done <- result{out, err}
		}()
		select {
		case r := <-done:
			if r.err == nil && len(r.out) > opts.MaxOutput {
				t.Fatalf("output of %d bytes is over the limit of %d", len(r.out), opts.MaxOutput)
			}
			if r.err != nil && strings.Contains(r.err.Error(), stepFunc) && !strings.Contains(src, stepFunc) {
				t.Fatalf("the error shows the counter, which the template never named: %v", r.err)
			}
			if grew := allocated() - before; grew > 1<<30 {
				t.Fatalf("the rendering allocated %d MiB, with a budget of %d", grew>>20, opts.MaxBuilt>>20)
			}
		case <-time.After(30 * time.Second):
			t.Fatalf("the rendering did not end in 30 seconds")
		}
	})
}

// FuzzRenderEscapesData puts whatever it is given where data goes in every context a template can have, and
// holds the output to the markup the template itself wrote: the data adds no tag, quote or attribute.
func FuzzRenderEscapesData(f *testing.F) {
	const tpl = `<p>{{.v}}</p><a href="/x?q={{.v}}" title="{{.v}}">t</a><script>var s = {{.v}}; var o = {"k": {{.v}}};</script>` +
		`<style>p { content: {{.v}}; }</style><textarea>{{.v}}</textarea><input value='{{.v}}' data-x={{.v}}>` +
		`<!-- {{.v}} --><b onclick="f({{.v}})" style="width: {{.v}}">{{range .l}}{{.}}{{end}}{{with .v}}{{.}}{{end}}</b>`
	baseline, err := Render(tpl, map[string]any{"v": "x", "l": []any{"y"}}, Options{})
	if err != nil {
		f.Fatal(err)
	}
	want := shape(baseline)
	if len(want) < 12 {
		f.Fatalf("the baseline has %d tags, which is too few to mean anything: %q", len(want), baseline)
	}
	for _, seed := range []string{
		"x", "<script>alert(1)</script>", `"><img src=x onerror=alert(1)>`, `' onmouseover='alert(1)`, `</style><script>`,
		"javascript:alert(1)", "</textarea><b>", "-->", "  ", "{{.v}}", "\x00", "\xff\xfe", "a b\tc\nd", "${1}", "`x`",
		"expression(alert(1))", "url(javascript:alert(1))", "\\22 onload", "&lt;&gt;&amp;", "%3Cscript%3E",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, v string) {
		if len(v) > 1<<12 {
			t.Skip()
		}
		out, err := Render(tpl, map[string]any{"v": v, "l": []any{"y"}}, Options{})
		if err != nil {
			t.Fatalf("rendering %q failed: %v", v, err)
		}
		if got := shape(out); !slices.Equal(got, want) {
			t.Fatalf("the data %q changed the markup\n got %q\nwant %q\n%s", v, got, want, out)
		}
	})
}
