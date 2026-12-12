package config

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestDiff(t *testing.T) {
	a, b := Default(), Default()
	if d := Diff(a, b); len(d) != 0 {
		t.Fatalf("identical configurations differ: %v", d)
	}
	b.Logging.Level = "debug"
	b.Security.URLPolicy.AllowedHosts = []string{"example.com", "*.example.org"}
	b.Limits.MaxBatchSize = a.Limits.MaxBatchSize + 1
	b.Limits.MaxOperationTimeout = Duration(90 * time.Second)
	b.Server.Port = a.Server.Port + 1
	b.Security.Tokens.Secret = "hunter2"
	b.Security.Keys = []KeyConfig{{Name: "ci", Hash: "sha256:abc"}}
	b.Telemetry.Tracing.Headers = map[string]string{"authorization": "Bearer t"}
	got := map[string]Change{}
	for _, c := range Diff(a, b) {
		got[c.Path] = c
	}
	if c := got["logging.level"]; c.Old != "info" || c.New != "debug" {
		t.Errorf("level: %+v", c)
	}
	if c := got["security.urlPolicy.allowedHosts"]; len(c.New.([]any)) != 2 {
		t.Errorf("list: %+v", c)
	}
	if c := got["limits.maxOperationTimeout"]; c.New != "1m30s" {
		t.Errorf("duration: %+v", c)
	}
	if c := got["security.tokens.secret"]; !c.Secret || c.Old != nil || c.New != nil {
		t.Errorf("a secret is shown: %+v", c)
	}
	if c, ok := got["security.keys"]; !ok || c.New != nil || c.Old != nil {
		t.Errorf("a list of objects must be reported without values: %+v", c)
	}
	if c, ok := got["telemetry.tracing.headers"]; !ok || c.New != nil {
		t.Errorf("a map must be reported without values: %+v", c)
	}
	if len(got) != 8 {
		t.Errorf("unexpected changes: %v", got)
	}
	// Empty and missing lists are the same thing.
	a.Security.APIKeys, b.Security.APIKeys = nil, []string{}
	for _, c := range Diff(a, b) {
		if c.Path == "security.apiKeys" {
			t.Errorf("an empty list differs from a missing one")
		}
	}
}

func TestLiveClassification(t *testing.T) {
	for path, want := range map[string]bool{
		"logging.level":                   true,
		"logging.sampling.enabled":        true,
		"logging.format":                  false,
		"logging.levelx":                  false,
		"security.urlPolicy.allowedHosts": true,
		"security.keys":                   true,
		"security.apiKeys":                false,
		"security.maxConcurrentRequests":  false,
		"limits.maxBatchSize":             true,
		"limits.guards.minFreeDiskBytes":  true,
		"limits.guards.interval":          false,
		"limits.guards.enabled":           false,
		"limits.breaker.window":           false,
		"server.port":                     false,
		"telemetry.tracing.sampleRatio":   false,
		"browser.poolSize":                false,
		"limits":                          true,
		"cache.enabled":                   true,
		"cache.ttl":                       true,
		"cache.operations":                true,
		"cache":                           true,
		"cachex":                          false,
	} {
		if got := Live(path); got != want {
			t.Errorf("Live(%q) = %v, want %v", path, got, want)
		}
	}
}

// mutateAll changes every leaf of a configuration so that Diff reports it.
func mutateAll(v reflect.Value) {
	t := v.Type()
	for i := 0; i < t.NumField(); i++ {
		if !t.Field(i).IsExported() {
			continue
		}
		f := v.Field(i)
		switch {
		case f.Type() == reflect.TypeOf(Duration(0)):
			f.SetInt(f.Int() + int64(7*time.Second))
		case f.Kind() == reflect.Struct:
			mutateAll(f)
		case f.Kind() == reflect.Bool:
			f.SetBool(!f.Bool())
		case f.Kind() == reflect.Int, f.Kind() == reflect.Int64, f.Kind() == reflect.Int32:
			f.SetInt(f.Int() + 7)
		case f.Kind() == reflect.Float64:
			f.SetFloat(f.Float() + 0.25)
		case f.Kind() == reflect.String:
			f.SetString(f.String() + "x")
		case f.Kind() == reflect.Slice:
			f.Set(reflect.Append(f, reflect.Zero(f.Type().Elem())))
			if f.Type().Elem().Kind() == reflect.String {
				f.Index(f.Len() - 1).SetString("x")
			}
		case f.Kind() == reflect.Map:
			m := reflect.MakeMap(f.Type())
			if f.Type().Key().Kind() == reflect.String && f.Type().Elem().Kind() == reflect.String {
				m.SetMapIndex(reflect.ValueOf("x").Convert(f.Type().Key()), reflect.ValueOf("y").Convert(f.Type().Elem()))
			}
			f.Set(m)
		}
	}
}

// TestMergedMatchesLive keeps Live and Merged in step: after applying a
// reload, exactly the settings Live calls restart-only still differ.
func TestMergedMatchesLive(t *testing.T) {
	running, fresh := Default(), Default()
	mutateAll(reflect.ValueOf(fresh).Elem())
	all := Diff(running, fresh)
	if len(all) < 100 {
		t.Fatalf("the mutation reached only %d settings", len(all))
	}
	left := map[string]bool{}
	for _, c := range Diff(Merged(running, fresh), fresh) {
		left[c.Path] = true
	}
	live := 0
	for _, c := range all {
		switch {
		case Live(c.Path) && left[c.Path]:
			t.Errorf("%s is live but a reload does not apply it", c.Path)
		case !Live(c.Path) && !left[c.Path]:
			t.Errorf("%s needs a restart but Merged applies it", c.Path)
		}
		if Live(c.Path) {
			live++
		}
	}
	if live < 20 || strings.Contains(strings.Join(keysOf(left), ","), "limits.maxBatchSize") {
		t.Errorf("live settings: %d", live)
	}
	l, r := SplitChanges(all)
	if len(l)+len(r) != len(all) || len(l) != live {
		t.Errorf("SplitChanges: %d live, %d restart of %d", len(l), len(r), len(all))
	}
}

func keysOf(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// TestFieldsMarkLiveSettings keeps the configuration catalogue (and the
// reference generated from it) in step with what a reload applies.
func TestFieldsMarkLiveSettings(t *testing.T) {
	live := map[string]bool{}
	for _, f := range Fields(Default()) {
		live[f.Path] = f.Live
		if f.Live != Live(f.Path) {
			t.Fatalf("%s: Field.Live %v, Live() %v", f.Path, f.Live, Live(f.Path))
		}
	}
	for _, p := range []string{"logging.level", "logging.sampling.slowRate", "security.urlPolicy.allowedHosts", "limits.maxBatchSize", "limits.guards.minFreeDiskBytes"} {
		if !live[p] {
			t.Errorf("%s should reload live", p)
		}
	}
	for _, p := range []string{"server.port", "logging.format", "limits.breaker.enabled", "limits.guards.enabled", "limits.guards.interval", "browser.maxRssMb"} {
		if live[p] {
			t.Errorf("%s needs a restart", p)
		}
	}
}
