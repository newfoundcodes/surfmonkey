package htmltemplate

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestRender(t *testing.T) {
	data := json.RawMessage(`{"name":"<b>Jane</b>","items":[{"sku":"A","price":12.5,"qty":2},{"sku":"B","price":3,"qty":1}],"when":"2026-11-15T20:00:00Z","note":null}`)
	src := `<h1>Hello {{.name}}</h1>
<ul>{{range .items}}<li>{{.sku}}: {{money "$" (mul .price .qty)}}</li>{{end}}</ul>
<p>{{date "long" .when}} · {{len .items}} items · {{default "none" .note}} · {{.missing}}</p>
<script>var data = {{json .items}};</script>
<a href="{{.name}}">x</a>{{"<i>raw</i>" | safeHTML}}`
	out, err := Render(src, data, Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Hello &lt;b&gt;Jane&lt;/b&gt;", "<li>A: $25.00</li>", "<li>B: $3.00</li>", "November 15, 2026 · 2 items · none · </p>", `var data = [{"price":12.5,"qty":2,"sku":"A"}`, "<i>raw</i>", `href="%3cb%3eJane%3c/b%3e"`} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	// Strict mode rejects missing keys.
	if _, err := Render(`{{.missing}}`, data, Options{Strict: true}); err == nil {
		t.Fatal("expected strict error")
	}
	// Syntax errors are reported.
	if _, err := Render(`{{if}}`, data, Options{}); err == nil {
		t.Fatal("expected parse error")
	}
	// Output limits hold.
	if _, err := Render(`{{range seq 100000}}xxxxxxxxxx{{end}}`, nil, Options{MaxOutput: 1024}); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("expected size error, got %v", err)
	}
	// Recursion is cut off by the engine.
	if _, err := Render(`{{define "r"}}{{template "r"}}{{end}}{{template "r"}}`, nil, Options{}); err == nil {
		t.Fatal("expected recursion error")
	}
	// Helpers.
	out, err = Render(`{{number 0 1234567.891}}|{{percent 0.256}}|{{truncate 5 "abcdefgh"}}|{{upper "x"}}|{{seq 3}}|{{ternary true "a" "b"}}|{{title "hello world"}}`, nil, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if out != "1,234,568|25.60%|abcd…|X|[0 1 2]|a|Hello World" {
		t.Fatalf("helpers: %s", out)
	}
}
