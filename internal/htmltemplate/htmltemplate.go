// Package htmltemplate renders request supplied HTML with Go's html/template
// engine so callers can send a template plus JSON data instead of
// assembling markup themselves. Output is contextually escaped; the
// safeHTML function opts a value out of escaping on purpose.
package htmltemplate

import (
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"math"
	"strconv"
	"strings"
	"time"
)

// Options tune rendering.
type Options struct {
	// Strict makes references to missing map keys fail instead of
	// rendering an empty value.
	Strict bool
	// MaxOutput bounds the rendered size in bytes (0 = 8 MiB).
	MaxOutput int
}

// ErrTooLarge is returned when the rendered output exceeds the limit.
var ErrTooLarge = errors.New("rendered template exceeds the size limit")

// Render executes src against data (decoded JSON or any Go value).
func Render(src string, data any, opts Options) (string, error) {
	if raw, ok := data.(json.RawMessage); ok {
		var v any
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &v); err != nil {
				return "", fmt.Errorf("templateData: %w", err)
			}
		}
		data = v
	}
	t := template.New("page").Funcs(Funcs())
	if opts.Strict {
		t = t.Option("missingkey=error")
	} else {
		t = t.Option("missingkey=zero")
	}
	t, err := t.Parse(src)
	if err != nil {
		return "", fmt.Errorf("template: %w", err)
	}
	limit := opts.MaxOutput
	if limit <= 0 {
		limit = 8 << 20
	}
	w := &limitedBuilder{limit: limit}
	if err := t.Execute(w, data); err != nil {
		if errors.Is(err, ErrTooLarge) {
			return "", ErrTooLarge
		}
		return "", fmt.Errorf("template: %w", err)
	}
	// html/template prints "<no value>" for nil interface values; callers
	// expect empty strings for optional fields.
	return strings.ReplaceAll(w.String(), "&lt;no value&gt;", ""), nil
}

type limitedBuilder struct {
	strings.Builder
	limit int
}

func (l *limitedBuilder) Write(p []byte) (int, error) {
	if l.Len()+len(p) > l.limit {
		return 0, ErrTooLarge
	}
	return l.Builder.Write(p)
}

// Funcs returns the helper functions available to templates.
func Funcs() template.FuncMap {
	return template.FuncMap{
		"upper":     strings.ToUpper,
		"lower":     strings.ToLower,
		"title":     titleCase,
		"trim":      strings.TrimSpace,
		"replace":   strings.ReplaceAll,
		"contains":  strings.Contains,
		"hasPrefix": strings.HasPrefix,
		"hasSuffix": strings.HasSuffix,
		"split":     strings.Split,
		"join":      func(sep string, items []any) string { return joinAny(items, sep) },
		"repeat":    func(n int, s string) string { return strings.Repeat(s, clampInt(n, 0, 10000)) },
		"default":   defaultValue,
		"coalesce":  coalesce,
		"json":      toJSON,
		// The safe* helpers mark a value as trusted and skip escaping; that
		// is their documented purpose, for HTML the template author built.
		"safeHTML": func(s string) template.HTML { return template.HTML(s) }, //nolint:gosec // deliberate escape hatch
		"safeURL":  func(s string) template.URL { return template.URL(s) },   //nolint:gosec // deliberate escape hatch
		"safeCSS":  func(s string) template.CSS { return template.CSS(s) },   //nolint:gosec // deliberate escape hatch
		"safeJS":   func(s string) template.JS { return template.JS(s) },     //nolint:gosec // deliberate escape hatch
		"add":      func(a, b any) float64 { return num(a) + num(b) },
		"sub":      func(a, b any) float64 { return num(a) - num(b) },
		"mul":      func(a, b any) float64 { return num(a) * num(b) },
		"div": func(a, b any) float64 {
			if num(b) == 0 {
				return math.NaN()
			}
			return num(a) / num(b)
		},
		"mod": func(a, b any) int {
			if int(num(b)) == 0 {
				return 0
			}
			return int(num(a)) % int(num(b))
		},
		"round":   func(places int, v any) float64 { f := math.Pow(10, float64(places)); return math.Round(num(v)*f) / f },
		"int":     func(v any) int { return int(num(v)) },
		"number":  formatNumber,
		"money":   formatMoney,
		"percent": func(v any) string { return formatNumber(2, num(v)*100) + "%" },
		"seq":     seq,
		"len":     length,
		"first": func(items []any) any {
			if len(items) == 0 {
				return nil
			}
			return items[0]
		},
		"last": func(items []any) any {
			if len(items) == 0 {
				return nil
			}
			return items[len(items)-1]
		},
		"slice":     sliceAny,
		"dict":      dict,
		"get":       get,
		"keys":      keys,
		"now":       time.Now,
		"date":      formatDate,
		"parseDate": parseDate,
		"duration":  func(v any) string { return (time.Duration(num(v)) * time.Millisecond).String() },
		"nl2br": func(s string) template.HTML {
			// Escaped first, so only the <br> tags are markup.
			return template.HTML(strings.ReplaceAll(template.HTMLEscapeString(s), "\n", "<br>")) //nolint:gosec // input is escaped above
		},
		"truncate": truncate,
		"ternary": func(cond bool, a, b any) any {
			if cond {
				return a
			}
			return b
		},
	}
}

func titleCase(s string) string {
	words := strings.Fields(s)
	for i, w := range words {
		r := []rune(w)
		r[0] = []rune(strings.ToUpper(string(r[0])))[0]
		words[i] = string(r)
	}
	return strings.Join(words, " ")
}

func joinAny(items []any, sep string) string {
	parts := make([]string, 0, len(items))
	for _, it := range items {
		parts = append(parts, fmt.Sprint(it))
	}
	return strings.Join(parts, sep)
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func isEmpty(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return x == ""
	case bool:
		return !x
	case float64:
		return x == 0
	case int:
		return x == 0
	case []any:
		return len(x) == 0
	case map[string]any:
		return len(x) == 0
	}
	return false
}

func defaultValue(def, v any) any {
	if isEmpty(v) {
		return def
	}
	return v
}

func coalesce(vals ...any) any {
	for _, v := range vals {
		if !isEmpty(v) {
			return v
		}
	}
	return nil
}

func toJSON(v any) template.JS {
	b, err := json.Marshal(v)
	if err != nil {
		return "null"
	}
	// encoding/json escapes <, > and & in strings, so the literal cannot
	// close a <script> element or inject markup.
	return template.JS(b) //nolint:gosec // JSON produced by encoding/json with HTML escaping
}

func num(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case float32:
		return float64(x)
	case int:
		return float64(x)
	case int64:
		return float64(x)
	case int32:
		return float64(x)
	case json.Number:
		f, _ := x.Float64()
		return f
	case string:
		f, _ := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f
	case bool:
		if x {
			return 1
		}
	}
	return 0
}

// formatNumber renders v with the given decimals and thousands separators.
func formatNumber(decimals int, v any) string {
	f := num(v)
	neg := f < 0
	if neg {
		f = -f
	}
	s := strconv.FormatFloat(f, 'f', clampInt(decimals, 0, 10), 64)
	intPart, frac, _ := strings.Cut(s, ".")
	var b strings.Builder
	for i, r := range intPart {
		if i > 0 && (len(intPart)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	out := b.String()
	if frac != "" {
		out += "." + frac
	}
	if neg {
		out = "-" + out
	}
	return out
}

func formatMoney(symbol string, v any) string {
	s := formatNumber(2, v)
	if strings.HasPrefix(s, "-") {
		return "-" + symbol + s[1:]
	}
	return symbol + s
}

func seq(args ...int) []int {
	start, end, step := 0, 0, 1
	switch len(args) {
	case 1:
		end = args[0]
	case 2:
		start, end = args[0], args[1]
	case 3:
		start, end, step = args[0], args[1], args[2]
	default:
		return nil
	}
	if step == 0 {
		return nil
	}
	var out []int
	for i := start; (step > 0 && i < end) || (step < 0 && i > end); i += step {
		out = append(out, i)
		if len(out) >= 100000 {
			break
		}
	}
	return out
}

func length(v any) int {
	switch x := v.(type) {
	case string:
		return len([]rune(x))
	case []any:
		return len(x)
	case map[string]any:
		return len(x)
	case []int:
		return len(x)
	case []string:
		return len(x)
	}
	return 0
}

func sliceAny(items []any, from, to int) []any {
	if from < 0 {
		from = 0
	}
	if to > len(items) || to < 0 {
		to = len(items)
	}
	if from > to {
		return nil
	}
	return items[from:to]
}

func dict(kv ...any) map[string]any {
	out := make(map[string]any, len(kv)/2)
	for i := 0; i+1 < len(kv); i += 2 {
		out[fmt.Sprint(kv[i])] = kv[i+1]
	}
	return out
}

func get(m map[string]any, key string) any {
	if m == nil {
		return nil
	}
	return m[key]
}

func keys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// formatDate formats a time, RFC 3339 string or Unix timestamp (seconds or
// milliseconds) with a Go layout. Common aliases are accepted.
func formatDate(layout string, v any) string {
	t, ok := toTime(v)
	if !ok {
		return ""
	}
	switch strings.ToLower(layout) {
	case "", "rfc3339":
		layout = time.RFC3339
	case "date":
		layout = "2006-01-02"
	case "time":
		layout = "15:04:05"
	case "datetime":
		layout = "2006-01-02 15:04:05"
	case "long":
		layout = "January 2, 2006"
	case "short":
		layout = "Jan 2, 2006"
	}
	return t.Format(layout)
}

func parseDate(layout, value string) time.Time {
	if layout == "" {
		layout = time.RFC3339
	}
	t, err := time.Parse(layout, value)
	if err != nil {
		return time.Time{}
	}
	return t
}

func toTime(v any) (time.Time, bool) {
	switch x := v.(type) {
	case time.Time:
		return x, true
	case *time.Time:
		if x == nil {
			return time.Time{}, false
		}
		return *x, true
	case string:
		for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05", "2006-01-02 15:04:05", "2006-01-02"} {
			if t, err := time.Parse(layout, x); err == nil {
				return t, true
			}
		}
		if f, err := strconv.ParseFloat(x, 64); err == nil {
			return toTime(f)
		}
	case float64, int, int64:
		f := num(x)
		if f > 1e11 {
			return time.UnixMilli(int64(f)).UTC(), true
		}
		return time.Unix(int64(f), 0).UTC(), true
	}
	return time.Time{}, false
}

func truncate(n int, s string) string {
	r := []rune(s)
	if n <= 0 || len(r) <= n {
		return s
	}
	if n <= 1 {
		return string(r[:n])
	}
	return string(r[:n-1]) + "…"
}
