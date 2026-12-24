package api

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/newfoundcodes/surfmonkey/internal/browser"
	"github.com/newfoundcodes/surfmonkey/internal/config"
	"github.com/newfoundcodes/surfmonkey/internal/metrics"
)

// metricFamilies starts a server without a browser and lists what it
// registers: the source of truth for the dashboard and the alert rules.
func metricFamilies(t *testing.T) map[string]metrics.Description {
	t.Helper()
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	cfg.Jobs.Enabled = true
	eng, err := browser.New(browser.Options{Browser: cfg.Browser, Limits: cfg.Limits, Sessions: cfg.Sessions, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	srv, err := New(Options{Config: cfg, Engine: eng, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	shutDownAtEnd(t, srv)
	out := map[string]metrics.Description{}
	for _, d := range srv.metrics.Describe() {
		out[d.Name] = d
	}
	return out
}

// TestMetricNamingConventions keeps the exposition lint-clean: counters end
// in _total and nothing else does, histograms carry their unit, and no
// label collides with the ones Prometheus attaches to every target.
func TestMetricNamingConventions(t *testing.T) {
	name := regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
	for n, d := range metricFamilies(t) {
		if !name.MatchString(n) {
			t.Errorf("%s: not snake case", n)
		}
		if d.Help == "" {
			t.Errorf("%s: no help text", n)
		}
		switch d.Type {
		case "counter":
			if !strings.HasSuffix(n, "_total") {
				t.Errorf("%s: a counter must end in _total", n)
			}
		case "gauge":
			if strings.HasSuffix(n, "_total") {
				t.Errorf("%s: a gauge must not end in _total", n)
			}
		case "histogram":
			if !strings.HasSuffix(n, "_seconds") && !strings.HasSuffix(n, "_bytes") {
				t.Errorf("%s: a histogram needs a unit suffix", n)
			}
		default:
			t.Errorf("%s: unknown type %q", n, d.Type)
		}
		for _, l := range d.Labels {
			if l == "instance" || l == "job" || l == "le" || l == "quantile" {
				t.Errorf("%s: label %q collides with a label Prometheus sets", n, l)
			}
		}
	}
}

var (
	metricRef  = regexp.MustCompile(`\b((?:surfmonkey|go|process)_[a-z0-9_]+)\b`)
	selectorRE = regexp.MustCompile(`\b((?:surfmonkey|go|process)_[a-z0-9_]+)\s*\{([^}]*)\}`)
	matcherRE  = regexp.MustCompile(`([a-zA-Z_][a-zA-Z0-9_]*)\s*(?:=~|!~|!=|=)`)
	byRE       = regexp.MustCompile(`\b(?:by|without)\s*\(([^)]*)\)`)
)

// checkExpr verifies a PromQL expression against the registered metrics:
// every metric it names exists (histograms through _bucket, _sum or
// _count), every label it matches or groups by belongs to one of them, and
// its delimiters balance. A real parser also checks the files in CI
// (promtool); this keeps the repository honest without one.
func checkExpr(t *testing.T, where, expr string, fams map[string]metrics.Description) {
	t.Helper()
	expr = strings.NewReplacer("$__rate_interval", "5m", "$__interval", "1m").Replace(expr)
	if err := balanced(expr); err != nil {
		t.Errorf("%s: %v in %q", where, err, expr)
		return
	}
	labelsOf := map[string]bool{"job": true, "instance": true, "le": true}
	resolve := func(name string) (metrics.Description, bool) {
		if d, ok := fams[name]; ok {
			return d, true
		}
		for _, suf := range []string{"_bucket", "_sum", "_count"} {
			if base := strings.TrimSuffix(name, suf); base != name {
				if d, ok := fams[base]; ok && d.Type == "histogram" {
					return d, true
				}
			}
		}
		return metrics.Description{}, false
	}
	refs := metricRef.FindAllStringSubmatch(expr, -1)
	if len(refs) == 0 && !regexp.MustCompile(`\bup\{`).MatchString(expr) {
		t.Errorf("%s: no Surfmonkey, Go or process metric in %q", where, expr)
	}
	for _, m := range refs {
		d, ok := resolve(m[1])
		if !ok {
			t.Errorf("%s: unknown metric %s in %q", where, m[1], expr)
			continue
		}
		for _, l := range d.Labels {
			labelsOf[l] = true
		}
	}
	for _, m := range selectorRE.FindAllStringSubmatch(expr, -1) {
		d, ok := resolve(m[1])
		if !ok {
			continue
		}
		have := map[string]bool{"job": true, "instance": true, "le": true}
		for _, l := range d.Labels {
			have[l] = true
		}
		// Strip the quoted values before looking for label names.
		body := regexp.MustCompile(`"[^"]*"`).ReplaceAllString(m[2], `""`)
		for _, mm := range matcherRE.FindAllStringSubmatch(body, -1) {
			if !have[mm[1]] {
				t.Errorf("%s: %s has no label %q (in %q)", where, m[1], mm[1], expr)
			}
		}
	}
	for _, m := range byRE.FindAllStringSubmatch(expr, -1) {
		for _, l := range strings.Split(m[1], ",") {
			if l = strings.TrimSpace(l); l != "" && !labelsOf[l] {
				t.Errorf("%s: groups by %q, which none of the metrics in %q carries", where, l, expr)
			}
		}
	}
}

var errUnbalanced = errors.New("unbalanced delimiters")

// balanced checks parentheses, brackets, braces and quotes.
func balanced(s string) error {
	var stack []rune
	closer := map[rune]rune{')': '(', ']': '[', '}': '{'}
	inStr := false
	for _, r := range s {
		switch {
		case r == '"':
			inStr = !inStr
		case inStr:
		case r == '(' || r == '[' || r == '{':
			stack = append(stack, r)
		case r == ')' || r == ']' || r == '}':
			if len(stack) == 0 || stack[len(stack)-1] != closer[r] {
				return errUnbalanced
			}
			stack = stack[:len(stack)-1]
		}
	}
	if inStr || len(stack) > 0 {
		return errUnbalanced
	}
	return nil
}

type dashboardFile struct {
	Title         string `json:"title"`
	UID           string `json:"uid"`
	SchemaVersion int    `json:"schemaVersion"`
	Templating    struct {
		List []struct {
			Name string `json:"name"`
			Type string `json:"type"`
		} `json:"list"`
	} `json:"templating"`
	Annotations struct {
		List []struct {
			Name string `json:"name"`
			Expr string `json:"expr"`
		} `json:"list"`
	} `json:"annotations"`
	Panels []struct {
		ID         int    `json:"id"`
		Type       string `json:"type"`
		Title      string `json:"title"`
		Desc       string `json:"description"`
		Datasource struct {
			UID string `json:"uid"`
		} `json:"datasource"`
		GridPos struct {
			H, W, X, Y int
		} `json:"gridPos"`
		Targets []struct {
			Expr  string `json:"expr"`
			RefID string `json:"refId"`
		} `json:"targets"`
	} `json:"panels"`
}

// TestGrafanaDashboard validates the shipped dashboard: it parses, panels
// have unique ids and do not overlap, every query names metrics the server
// registers, and the variables the queries use are defined.
func TestGrafanaDashboard(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "packaging", "observability", "grafana-dashboard.json"))
	if err != nil {
		t.Skip("packaging files not available")
	}
	var d dashboardFile
	if err := json.Unmarshal(data, &d); err != nil {
		t.Fatalf("dashboard is not valid JSON: %v", err)
	}
	if d.Title == "" || d.UID == "" || d.SchemaVersion < 36 || len(d.Panels) < 30 {
		t.Fatalf("dashboard looks incomplete: title %q uid %q schema %d panels %d", d.Title, d.UID, d.SchemaVersion, len(d.Panels))
	}
	vars := map[string]bool{}
	for _, v := range d.Templating.List {
		vars[v.Name] = true
	}
	for _, want := range []string{"datasource", "job", "instance"} {
		if !vars[want] {
			t.Errorf("template variable %q is missing", want)
		}
	}
	fams := metricFamilies(t)
	ids := map[int]string{}
	type rect struct{ x0, y0, x1, y1 int }
	var rects []rect
	var titles []string
	queries := 0
	for _, p := range d.Panels {
		if other, dup := ids[p.ID]; dup {
			t.Errorf("panel id %d used by %q and %q", p.ID, other, p.Title)
		}
		ids[p.ID] = p.Title
		if p.Title == "" {
			t.Errorf("panel %d has no title", p.ID)
		}
		g := p.GridPos
		if g.W <= 0 || g.H <= 0 || g.X < 0 || g.X+g.W > 24 {
			t.Errorf("%q: bad grid position %+v", p.Title, g)
		}
		r := rect{g.X, g.Y, g.X + g.W, g.Y + g.H}
		for i, o := range rects {
			if r.x0 < o.x1 && o.x0 < r.x1 && r.y0 < o.y1 && o.y0 < r.y1 {
				t.Errorf("%q overlaps %q", p.Title, titles[i])
			}
		}
		rects, titles = append(rects, r), append(titles, p.Title)
		if p.Type == "row" {
			continue
		}
		if p.Desc == "" {
			t.Errorf("%q: no description", p.Title)
		}
		if p.Datasource.UID != "${datasource}" {
			t.Errorf("%q: data source %q, want the ${datasource} variable", p.Title, p.Datasource.UID)
		}
		if len(p.Targets) == 0 {
			t.Errorf("%q: no queries", p.Title)
		}
		refs := map[string]bool{}
		for _, tg := range p.Targets {
			queries++
			if tg.RefID == "" || refs[tg.RefID] {
				t.Errorf("%q: missing or repeated refId %q", p.Title, tg.RefID)
			}
			refs[tg.RefID] = true
			checkExpr(t, "panel "+p.Title, tg.Expr, fams)
			for _, v := range regexp.MustCompile(`\$([a-z_]+)`).FindAllStringSubmatch(tg.Expr, -1) {
				if !vars[v[1]] && !strings.HasPrefix(v[1], "__") {
					t.Errorf("%q: undefined variable $%s", p.Title, v[1])
				}
			}
		}
	}
	for _, a := range d.Annotations.List {
		if a.Expr != "" {
			checkExpr(t, "annotation "+a.Name, a.Expr, fams)
		}
	}
	if queries < 50 {
		t.Errorf("only %d queries", queries)
	}
	// Every family the server registers for operators should show up
	// somewhere: a metric nobody charts is easy to forget. The list below
	// names the ones that are deliberately not on the dashboard.
	notCharted := map[string]bool{
		"go_gc_cycles_total": true, "go_gc_heap_allocs_bytes_total": true, "go_info": true, "go_memstats_heap_idle_bytes": true,
		"go_memstats_heap_inuse_bytes": true, "go_memstats_next_gc_bytes": true, "go_memstats_stack_inuse_bytes": true,
		"go_memstats_sys_bytes": true, "go_sched_gomaxprocs_threads": true, "process_virtual_memory_bytes": true,
		"surfmonkey_browser_navigations_total": true, "surfmonkey_browser_screenshots_total": true, "surfmonkey_browser_pdfs_total": true,
		"surfmonkey_browser_pages_opened_total": true, "surfmonkey_browser_rss_bytes": true, "surfmonkey_directory_files": true,
		"surfmonkey_uptime_seconds": true,
	}
	all := string(data)
	var missing []string
	for n := range fams {
		if !notCharted[n] && !strings.Contains(all, n) {
			missing = append(missing, n)
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Errorf("registered metrics that no panel charts (add a panel or list them as deliberately left out): %v", missing)
	}
}

type alertFile struct {
	Groups []struct {
		Name  string `yaml:"name"`
		Rules []struct {
			Alert       string            `yaml:"alert"`
			Expr        string            `yaml:"expr"`
			For         string            `yaml:"for"`
			Labels      map[string]string `yaml:"labels"`
			Annotations map[string]string `yaml:"annotations"`
		} `yaml:"rules"`
	} `yaml:"groups"`
}

// TestPrometheusAlerts validates the shipped rules and their runbooks.
func TestPrometheusAlerts(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "packaging", "observability", "prometheus-alerts.yml"))
	if err != nil {
		t.Skip("packaging files not available")
	}
	var f alertFile
	if err := yaml.Unmarshal(data, &f); err != nil {
		t.Fatalf("rules are not valid YAML: %v", err)
	}
	fams := metricFamilies(t)
	docs := filepath.Join("..", "..", "docs", "src", "content", "docs")
	anchors, haveDocs := docsPage(docs, "operations/alerts")
	seen := map[string]bool{}
	for _, g := range f.Groups {
		if g.Name == "" || len(g.Rules) == 0 {
			t.Errorf("group %q is empty", g.Name)
		}
		for _, r := range g.Rules {
			if !strings.HasPrefix(r.Alert, "Surfmonkey") || seen[r.Alert] {
				t.Errorf("alert name %q is not unique or not prefixed", r.Alert)
			}
			seen[r.Alert] = true
			checkExpr(t, r.Alert, r.Expr, fams)
			if sev := r.Labels["severity"]; sev != "critical" && sev != "warning" && sev != "info" {
				t.Errorf("%s: severity %q", r.Alert, sev)
			}
			if r.For != "" {
				if _, err := time.ParseDuration(r.For); err != nil {
					t.Errorf("%s: for %q: %v", r.Alert, r.For, err)
				}
			}
			for _, k := range []string{"summary", "description", "runbook_url"} {
				v := r.Annotations[k]
				if v == "" {
					t.Errorf("%s: no %s annotation", r.Alert, k)
				}
				if strings.Count(v, "{{") != strings.Count(v, "}}") {
					t.Errorf("%s: unbalanced template in %s", r.Alert, k)
				}
			}
			want := docsSite + "/operations/alerts/#" + strings.ToLower(r.Alert)
			if got := r.Annotations["runbook_url"]; got != want {
				t.Errorf("%s: runbook_url %q, want %q", r.Alert, got, want)
			}
			if haveDocs && !anchors[strings.ToLower(r.Alert)] {
				t.Errorf("%s: no section in the alerts runbook page", r.Alert)
			}
		}
	}
	if len(seen) < 20 {
		t.Errorf("only %d alerts", len(seen))
	}
	// A runbook section without a rule is stale.
	if haveDocs {
		for a := range anchors {
			if strings.HasPrefix(a, "surfmonkey") && !seen[findAlert(seen, a)] {
				t.Errorf("runbook section %q has no alert rule", a)
			}
		}
	}
}

// findAlert maps a lower-case anchor back to the alert name.
func findAlert(seen map[string]bool, anchor string) string {
	for a := range seen {
		if strings.ToLower(a) == anchor {
			return a
		}
	}
	return ""
}
