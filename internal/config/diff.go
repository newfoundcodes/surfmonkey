package config

import (
	"reflect"
	"sort"
	"strings"
)

// Change is one setting that differs between two configurations.
type Change struct {
	Path   string `json:"path" doc:"Dotted path of the setting, as written in the configuration file." example:"security.urlPolicy.allowedHosts"`
	Old    any    `json:"old,omitempty" doc:"Value the running server uses. Left out for secrets and for lists of objects."`
	New    any    `json:"new,omitempty" doc:"Value in the configuration that was read. Left out for secrets and for lists of objects."`
	Secret bool   `json:"secret,omitempty" doc:"The setting holds a secret, so neither value is shown."`
}

// Diff lists every setting that differs between two configurations, sorted
// by path. Secrets (fields tagged secret:"true") are reported without their
// values; lists of objects (keys, tenants) and maps are reported as changed
// without values either, because they may carry secrets.
func Diff(old, fresh *Config) []Change {
	var out []Change
	diffStruct(reflect.ValueOf(old).Elem(), reflect.ValueOf(fresh).Elem(), "", &out)
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

func diffStruct(a, b reflect.Value, path string, out *[]Change) {
	t := a.Type()
	for i := 0; i < t.NumField(); i++ {
		sf := t.Field(i)
		if !sf.IsExported() {
			continue
		}
		name := strings.Split(sf.Tag.Get("yaml"), ",")[0]
		if name == "-" {
			continue
		}
		if name == "" {
			name = strings.ToLower(sf.Name)
		}
		p := name
		if path != "" {
			p = path + "." + name
		}
		av, bv := a.Field(i), b.Field(i)
		if av.Kind() == reflect.Struct && !isLeafType(av.Type()) {
			diffStruct(av, bv, p, out)
			continue
		}
		if equalValue(av, bv) {
			continue
		}
		ch := Change{Path: p}
		switch {
		case sf.Tag.Get("secret") == "true":
			ch.Secret = true
		case plainType(av.Type()):
			ch.Old, ch.New = plainValue(av), plainValue(bv)
		}
		*out = append(*out, ch)
	}
}

// equalValue compares two field values; an empty list equals a missing one.
func equalValue(a, b reflect.Value) bool {
	switch a.Kind() {
	case reflect.Slice, reflect.Map:
		if a.Len() == 0 && b.Len() == 0 {
			return true
		}
	}
	return reflect.DeepEqual(a.Interface(), b.Interface())
}

// plainType reports whether a value is safe and useful to show: scalars,
// durations and lists of scalars.
func plainType(t reflect.Type) bool {
	if t == reflect.TypeOf(Duration(0)) {
		return true
	}
	switch t.Kind() {
	case reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Float32, reflect.Float64, reflect.String:
		return true
	case reflect.Slice:
		return plainType(t.Elem())
	}
	return false
}

func plainValue(v reflect.Value) any {
	if v.Type() == reflect.TypeOf(Duration(0)) {
		return Duration(v.Int()).String()
	}
	if v.Kind() == reflect.Slice {
		out := make([]any, v.Len())
		for i := range out {
			out[i] = plainValue(v.Index(i))
		}
		return out
	}
	return v.Interface()
}

// liveSettings are the settings a running server applies without a restart
// (SIGHUP or POST /api/v1/admin/reload). Everything else needs one.
var liveSettings = []string{
	"logging.level",
	"logging.sampling",
	"security.urlPolicy",
	"security.keys",
	"limits",
	"cache",
}

// restartSettings are exceptions inside the live prefixes: the circuit
// breaker is built from its settings at start, and the resource guard's
// switch and sampling interval fix its goroutine.
var restartSettings = []string{
	"limits.breaker",
	"limits.guards.enabled",
	"limits.guards.interval",
}

// Live reports whether a running server applies a change of the setting
// at path without a restart.
func Live(path string) bool {
	if hasPathPrefix(path, restartSettings) {
		return false
	}
	return hasPathPrefix(path, liveSettings)
}

func hasPathPrefix(path string, prefixes []string) bool {
	for _, p := range prefixes {
		if path == p || strings.HasPrefix(path, p+".") {
			return true
		}
	}
	return false
}

// SplitChanges separates the changes a running server applies from those
// that need a restart.
func SplitChanges(changes []Change) (live, restart []Change) {
	for _, c := range changes {
		if Live(c.Path) {
			live = append(live, c)
		} else {
			restart = append(restart, c)
		}
	}
	return live, restart
}

// Merged returns a copy of running with the live settings of fresh: what a
// server that applied a reload runs with. Settings that need a restart keep
// their running values.
func Merged(running, fresh *Config) *Config {
	out := *running
	out.Logging.Level = fresh.Logging.Level
	out.Logging.Sampling = fresh.Logging.Sampling
	out.Security.URLPolicy = fresh.Security.URLPolicy
	out.Security.Keys = fresh.Security.Keys
	out.Limits = fresh.Limits
	out.Limits.Breaker = running.Limits.Breaker
	out.Limits.Guards.Enabled = running.Limits.Guards.Enabled
	out.Limits.Guards.Interval = running.Limits.Guards.Interval
	out.Cache = fresh.Cache
	return &out
}
