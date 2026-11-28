package htmltemplate

import (
	"errors"
	"runtime"
	"strings"
	"testing"
	"time"
)

// allocated returns the bytes the process has allocated so far.
func allocated() uint64 {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.TotalAlloc
}

func numbers(n int) []any {
	items := make([]any, n)
	for i := range items {
		items[i] = float64(i)
	}
	return items
}

// A function builds its whole result before any of it is written, so the limit on the output does not stop one
// that multiplies its argument, nor many of them kept in variables. Each of these would build gigabytes.
func TestTemplatesThatBuildTooMuchStopBeforeTheyDo(t *testing.T) {
	big := strings.Repeat("x", 1<<20)
	data := map[string]any{"big": big, "items": numbers(1000)}
	declare := func(n int, action string) string {
		var b strings.Builder
		for i := 0; i < n; i++ {
			b.WriteString(`{{$v` + string(rune('a'+i%26)) + strings.Repeat("z", i/26) + ` := ` + action + `}}`)
		}
		return b.String()
	}
	for name, src := range map[string]string{
		"repeat of repeat":     `{{repeat 10000 (repeat 10000 (repeat 10000 "abcdefghij"))}}`,
		"replace of a rune":    `{{replace (repeat 10000 (repeat 100 "x")) "" (repeat 10000 (repeat 100 "y"))}}`,
		"join with a sep":      `{{join (repeat 10000 (repeat 1000 "s")) (seq 100)}}`,
		"printf width":         `{{printf "%99999999d" 1}}`,
		"printf many":          `{{printf "` + strings.Repeat("%1000000d", 40) + `" 1}}`,
		"printf precision":     `{{printf "%.99999999f" 1.5}}`,
		"printf star":          `{{printf "%*d" 99999999 1}}`,
		"many values in vars":  declare(3000, `repeat 10000 (repeat 800 "x")`),
		"a big string, copied": declare(3000, `upper .big`),
		"print of a big value": `{{print ` + strings.Repeat(".big ", 2000) + `}}`,
		"html of big values":   `{{html ` + strings.Repeat(".big ", 200) + `}}`,
		"many lists":           declare(5000, `seq 100000`),
		"splits":               declare(3000, `split .big ""`),
	} {
		t.Run(name, func(t *testing.T) {
			before := allocated()
			_, err := Render(src, data, Options{MaxOutput: 1 << 20})
			if err == nil {
				t.Fatalf("a template that builds more than the limit allows has to fail")
			}
			if grew := allocated() - before; grew > 1<<30 {
				t.Fatalf("the template built %d MiB before it was stopped (error: %v)", grew>>20, err)
			}
		})
	}
}

func TestFunctionsThatBuildStillWorkWhereTheResultIsSmall(t *testing.T) {
	data := map[string]any{"list": []any{"a", "b"}, "name": "Ada <L>"}
	for src, want := range map[string]string{
		`{{repeat 3 "ab"}}`:                          "ababab",
		`{{repeat 0 "ab"}}`:                          "",
		`{{repeat -1 "ab"}}`:                         "",
		`{{replace "a-b-c" "-" "_"}}`:                "a_b_c",
		`{{replace "abc" "" "."}}`:                   ".a.b.c.",
		`{{join ", " .list}}`:                        "a, b",
		`{{printf "%05d|%-4s|%.2f" 42 "x" 3.14159}}`: "00042|x   |3.14",
		`{{printf "100%%"}}`:                         "100%",
		`{{printf "%[1]d %[1]d" 7}}`:                 "7 7",
		`{{print "a" 1 2 "b"}}`:                      "a1 2b",
		`{{println "a" 1}}`:                          "a 1\n",
		`{{html .name}}`:                             "Ada &lt;L&gt;",
		`{{html "a" .name 1 2}}`:                     "aAda &lt;L&gt;1 2",
		`{{html "a" .missing "b"}}`:                  "ab",
		`{{urlquery "a b" "&"}}`:                     "a&#43;b%26",
		`{{(html "<" ">") | len}}`:                   "8",
		`{{js "a'b"}}`:                               `a\&#39;b`,
		`{{urlquery "a b&c"}}`:                       "a&#43;b%26c",
		`{{len (seq 5)}}`:                            "5",
		`{{first .list}}{{last .list}}`:              "ab",
		`{{get (dict "k" "v") "k"}}`:                 "v",
		`{{.name | upper | trim}}`:                   "ADA &lt;L&gt;",
	} {
		got, err := Render(src, data, Options{})
		if err != nil || got != want {
			t.Errorf("%s: got %q, %v; want %q", src, got, err, want)
		}
	}
}

// Go's template engine has no limit on what a template does, so a loop in a loop over a list of a few thousand
// items would run for as long as it likes without writing a byte, and so would a body of many cheap actions.
func TestWorkIsCountedWhetherOrNotItWritesAnything(t *testing.T) {
	// A small budget, so that the test is quick with the race detector, which makes the engine 10 to 20 times
	// slower. Every template below is far over it, and the count of the steps does not depend on its size.
	opts := Options{MaxSteps: 100_000}
	data := map[string]any{"items": numbers(3000)}
	calls := strings.Repeat(`{{add 1 2}}`, 2000)
	cheap := strings.Repeat(`{{$x := .}}`, 2000)
	for name, src := range map[string]string{
		"nested range":      `{{range .items}}{{range $.items}}{{range $.items}}{{end}}{{end}}{{end}}`,
		"range of seq":      `{{range seq 100000}}{{range seq 100000}}{{end}}{{end}}`,
		"recursion":         `{{define "a"}}{{if .}}{{template "a" (sub . 1)}}{{template "a" (sub . 1)}}{{end}}{{end}}{{template "a" 60}}`,
		"with in range":     `{{range $.items}}{{range $.items}}{{with .}}{{if .}}{{end}}{{end}}{{end}}{{end}}{{range $.items}}{{range $.items}}{{range $.items}}{{end}}{{end}}{{end}}`,
		"calls in a loop":   `{{range seq 100000}}` + calls + `{{end}}`,
		"actions in a loop": `{{range seq 100000}}` + cheap + `{{end}}`,
		"calls in a call":   `{{range seq 1000}}{{range seq 1000}}{{add 1 (add 1 (add 1 (add 1 (add 1 (add 1 (add 1 (add 1 2)))))))}}{{end}}{{end}}`,
		"block in a loop":   `{{range seq 100000}}{{block "b" .}}{{range seq 100}}{{end}}{{end}}{{end}}`,
	} {
		t.Run(name, func(t *testing.T) {
			start := time.Now()
			_, err := Render(src, data, opts)
			if !errors.Is(err, ErrTooMuchWork) {
				t.Fatalf("want ErrTooMuchWork, got %v", err)
			}
			t.Logf("stopped after %s", time.Since(start).Round(time.Millisecond))
			if took := time.Since(start); took > 30*time.Second {
				t.Fatalf("stopped after %s", took)
			}
		})
	}
}

// The counter is a function that a template can call by name, like any other; calling it must cost steps, never
// give them back.
func TestATemplateCannotGiveItselfStepsBack(t *testing.T) {
	for _, src := range []string{
		`{{__step -4611686018427387904}}{{range seq 2000}}{{range seq 2000}}{{end}}{{end}}`,
		`{{__step -9223372036854775807}}{{__step -9223372036854775807}}{{range seq 2000}}{{range seq 2000}}{{end}}{{end}}`,
	} {
		if _, err := Render(src, nil, Options{MaxSteps: 10000}); !errors.Is(err, ErrTooMuchWork) {
			t.Errorf("%s: got %v", src, err)
		}
	}
	// Nor can it give back what the functions have built.
	if _, err := Render(`{{$a := repeat 10000 "abcdefghij"}}{{$b := repeat 10000 "abcdefghij"}}{{$c := repeat 10000 "abcdefghij"}}`, nil, Options{MaxBuilt: 150000}); !errors.Is(err, ErrTooMuchWork) {
		t.Errorf("three values of 100000 bytes in a budget of 150000: %v", err)
	}
}

func TestTheLimitsCanBeSetAndLeaveOrdinaryTemplatesAlone(t *testing.T) {
	rows := make([]any, 2000)
	for i := range rows {
		rows[i] = map[string]any{"name": "row", "n": float64(i)}
	}
	data := map[string]any{"rows": rows}
	src := `<table>{{range .rows}}<tr><td>{{.name | upper}}</td><td>{{number 2 .n}}</td>{{if gt .n 1000.0}}<td>late</td>{{else}}<td>early</td>{{end}}</tr>{{end}}</table>`
	got, err := Render(src, data, Options{})
	if err != nil {
		t.Fatalf("a table of two thousand rows is not too much work: %v", err)
	}
	if strings.Count(got, "<tr>") != 2000 {
		t.Fatalf("rows rendered: %d", strings.Count(got, "<tr>"))
	}
	if _, err := Render(src, data, Options{MaxSteps: 100}); !errors.Is(err, ErrTooMuchWork) {
		t.Fatalf("a limit of 100 steps stops the table: %v", err)
	}
	if _, err := Render(src, data, Options{MaxBuilt: 1000}); !errors.Is(err, ErrTooMuchWork) {
		t.Fatalf("a limit of 1000 bytes stops the table: %v", err)
	}
}

// The counter is an action in the template, so it must not show up in the output in any context a template can put
// an action in, nor in a template that is called from two of them (which the engine copies once for each).
func TestTheCounterWritesNothingInAnyContext(t *testing.T) {
	src := `{{define "v"}}{{if .a}}1{{else}}2{{end}}{{range .l}}{{.}}{{end}}{{end}}` +
		`<p title="{{if .a}}x{{end}}">{{if .a}}A{{end}}</p>` +
		`<a href="/p?q={{if .a}}1{{end}}">l</a>` +
		`<script>var v = {{template "v" .}}; var s = "{{if .a}}t{{end}}";</script>` +
		`<style>p { width: {{if .a}}10px{{end}}; }</style>` +
		`<b>{{template "v" .}}</b>` +
		`{{with .a}}<i>{{template "v" $}}</i>{{end}}`
	data := map[string]any{"a": true, "l": []any{"x", "y"}}
	got, err := Render(src, data, Options{})
	if err != nil {
		t.Fatal(err)
	}
	want := `<p title="x">A</p><a href="/p?q=1">l</a><script>var v = 1"x""y"; var s = "t";</script><style>p { width: 10px; }</style><b>1xy</b><i>1xy</i>`
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

// The limits are in the count of what a template does, not in how long it takes, so what a limit costs is what the
// default limits let a hostile template take: that is worth knowing, and worth keeping short.
func TestWhatTheDefaultLimitsCostInTime(t *testing.T) {
	if raceBuild {
		t.Skip("the cost of the default limits is measured without the race detector, which slows the engine 10 to 20 times")
	}
	items := make([]any, 3000)
	for i := range items {
		items[i] = float64(i)
	}
	start := time.Now()
	_, err := Render(`{{range .items}}{{range $.items}}{{add 1 .}}{{end}}{{end}}`, map[string]any{"items": items}, Options{})
	took := time.Since(start)
	if !errors.Is(err, ErrTooMuchWork) {
		t.Fatalf("want ErrTooMuchWork, got %v", err)
	}
	t.Logf("a template that runs out of steps took %s", took.Round(time.Millisecond))
	if took > 10*time.Second {
		t.Fatalf("took %s", took)
	}
}

func TestKeysAreSortedAndFastOnLargeMaps(t *testing.T) {
	m := map[string]any{}
	for i := 0; i < 200000; i++ {
		m[strings.Repeat("k", i%7)+string(rune('a'+i%26))+strings.Repeat("z", i%11)+string(rune('0'+i%10))+string(rune(0x100+i%5000))] = i
	}
	start := time.Now()
	got := keys(m)
	if took := time.Since(start); took > 5*time.Second {
		t.Fatalf("sorting %d keys took %s", len(m), took)
	}
	for i := 1; i < len(got); i++ {
		if got[i-1] > got[i] {
			t.Fatalf("keys are not sorted at %d: %q > %q", i, got[i-1], got[i])
		}
	}
}
