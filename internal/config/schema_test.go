package config

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// schemaCheck is a validator for the subset of JSON Schema the generator
// emits: type, properties, additionalProperties, items, enum, pattern,
// minimum, maximum and exclusiveMinimum. It returns one message per problem.
func schemaCheck(schema map[string]any, v any, path string) []string {
	var problems []string
	fail := func(format string, args ...any) { problems = append(problems, path+": "+fmt.Sprintf(format, args...)) }
	if types, ok := schemaTypes(schema["type"]); ok {
		match := false
		for _, t := range types {
			if jsonTypeIs(v, t) {
				match = true
			}
		}
		if !match {
			fail("%v is not of type %v", v, types)
			return problems
		}
	}
	if enum, ok := schema["enum"].([]any); ok {
		found := false
		for _, e := range enum {
			if reflect.DeepEqual(e, v) {
				found = true
			}
		}
		if !found {
			fail("%v is not one of %v", v, enum)
		}
	}
	switch x := v.(type) {
	case string:
		if p, ok := schema["pattern"].(string); ok && !regexp.MustCompile(p).MatchString(x) {
			fail("%q does not match %s", x, p)
		}
	case float64:
		if min, ok := schema["minimum"].(float64); ok && x < min {
			fail("%v is below the minimum %v", x, min)
		}
		if min, ok := schema["exclusiveMinimum"].(float64); ok && x <= min {
			fail("%v is not above %v", x, min)
		}
		if max, ok := schema["maximum"].(float64); ok && x > max {
			fail("%v is above the maximum %v", x, max)
		}
	case []any:
		if items, ok := schema["items"].(map[string]any); ok {
			for i, e := range x {
				problems = append(problems, schemaCheck(items, e, fmt.Sprintf("%s[%d]", path, i))...)
			}
		}
	case map[string]any:
		props, _ := schema["properties"].(map[string]any)
		extra := schema["additionalProperties"]
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			child := path + "." + k
			if path == "" {
				child = k
			}
			if sub, ok := props[k].(map[string]any); ok {
				problems = append(problems, schemaCheck(sub, x[k], child)...)
				continue
			}
			switch e := extra.(type) {
			case bool:
				if !e {
					problems = append(problems, child+": unknown setting")
				}
			case map[string]any:
				problems = append(problems, schemaCheck(e, x[k], child)...)
			}
		}
	}
	return problems
}

func schemaTypes(v any) ([]string, bool) {
	switch t := v.(type) {
	case string:
		return []string{t}, true
	case []any:
		out := make([]string, len(t))
		for i, e := range t {
			out[i], _ = e.(string)
		}
		return out, true
	}
	return nil, false
}

func jsonTypeIs(v any, t string) bool {
	switch t {
	case "null":
		return v == nil
	case "boolean":
		_, ok := v.(bool)
		return ok
	case "string":
		_, ok := v.(string)
		return ok
	case "number":
		_, ok := v.(float64)
		return ok
	case "integer":
		f, ok := v.(float64)
		return ok && f == math.Trunc(f)
	case "array":
		_, ok := v.([]any)
		return ok
	case "object":
		_, ok := v.(map[string]any)
		return ok
	}
	return false
}

func loadSchema(t *testing.T) map[string]any {
	t.Helper()
	raw, err := Schema()
	if err != nil {
		t.Fatal(err)
	}
	var schema map[string]any
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatalf("the schema is not JSON: %v", err)
	}
	return schema
}

// yamlToJSONValue decodes a YAML document into the values JSON would give.
func yamlToJSONValue(t *testing.T, doc []byte) any {
	t.Helper()
	var v any
	if err := yaml.Unmarshal(doc, &v); err != nil {
		t.Fatalf("yaml: %v", err)
	}
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("yaml to json: %v", err)
	}
	var out any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestSchemaIsStableAndWellFormed(t *testing.T) {
	a, err := Schema()
	if err != nil {
		t.Fatal(err)
	}
	b, _ := Schema()
	if string(a) != string(b) {
		t.Fatal("the schema is not deterministic")
	}
	schema := loadSchema(t)
	if schema["$schema"] != "http://json-schema.org/draft-07/schema#" || schema["$id"] != SchemaURL || schema["additionalProperties"] != false {
		t.Fatalf("header: %v %v %v", schema["$schema"], schema["$id"], schema["additionalProperties"])
	}
	props := schema["properties"].(map[string]any)
	for _, section := range []string{"server", "browser", "sessions", "security", "limits", "jobs", "logging", "telemetry", "metrics"} {
		sec, ok := props[section].(map[string]any)
		if !ok || sec["additionalProperties"] != false || sec["properties"] == nil {
			t.Errorf("section %s: %v", section, sec)
		}
	}
	// Properties follow the order of the configuration structs, not the
	// alphabet.
	if first := strings.Index(string(a), `"dataDir"`); first < 0 || first > strings.Index(string(a), `"server"`) {
		t.Error("properties are not in declaration order")
	}
	if strings.Contains(string(a), "\\u003c") {
		t.Error("descriptions are HTML escaped")
	}
}

// TestSchemaCoversEveryField walks the field catalogue the reference is
// generated from and finds each setting in the schema with its description,
// type and default, so a new setting cannot be left out.
func TestSchemaCoversEveryField(t *testing.T) {
	schema := loadSchema(t)
	for _, f := range Fields(Default()) {
		node := schema
		for _, part := range strings.Split(f.Path, ".") {
			props, _ := node["properties"].(map[string]any)
			next, ok := props[part].(map[string]any)
			if !ok {
				t.Fatalf("%s is not in the schema (stopped at %s)", f.Path, part)
			}
			node = next
		}
		if f.Doc != "" && node["description"] != f.Doc {
			t.Errorf("%s: description %q, want %q", f.Path, node["description"], f.Doc)
		}
		md, _ := node["markdownDescription"].(string)
		if !strings.Contains(md, f.Env) || !strings.Contains(md, "--"+f.Flag) {
			t.Errorf("%s: markdownDescription lacks the variable and flag: %q", f.Path, md)
		}
		if (node["x-reload"] == "live") != f.Live {
			t.Errorf("%s: x-reload %v, live %v", f.Path, node["x-reload"], f.Live)
		}
		want := map[string]string{"bool": "boolean", "int": "integer", "float": "number", "string": "string"}[f.Type]
		switch f.Type {
		case "duration":
			if !reflect.DeepEqual(node["type"], []any{"string", "number"}) {
				t.Errorf("%s: duration type %v", f.Path, node["type"])
			}
		case "list":
			if !reflect.DeepEqual(node["type"], []any{"array", "null"}) {
				t.Errorf("%s: list type %v", f.Path, node["type"])
			}
		default:
			// Maps (telemetry.tracing.headers) are flat key=value strings in
			// the catalogue and objects in a file.
			if reflect.DeepEqual(node["type"], []any{"object", "null"}) && f.Type == "string" {
				break
			}
			if want != "" && node["type"] != want {
				t.Errorf("%s: catalogue type %s, schema type %v", f.Path, f.Type, node["type"])
			}
		}
	}
}

// TestSchemaAcceptsWhatTheServerWrites validates the documents the product
// itself produces: the commented default configuration, its JSON form and
// the packaged configuration files.
func TestSchemaAcceptsWhatTheServerWrites(t *testing.T) {
	schema := loadSchema(t)
	doc, err := Default().MarshalYAMLDocument()
	if err != nil {
		t.Fatal(err)
	}
	if problems := schemaCheck(schema, yamlToJSONValue(t, doc), ""); len(problems) > 0 {
		t.Fatalf("config init output does not satisfy the schema:\n%s", strings.Join(problems, "\n"))
	}
	asJSON, err := json.Marshal(Default())
	if err != nil {
		t.Fatal(err)
	}
	var generic any
	if err := json.Unmarshal(asJSON, &generic); err != nil {
		t.Fatal(err)
	}
	if problems := schemaCheck(schema, generic, ""); len(problems) > 0 {
		t.Fatalf("the JSON form of the defaults does not satisfy the schema:\n%s", strings.Join(problems, "\n"))
	}
	files, _ := filepath.Glob("../../packaging/*/config.yaml")
	if len(files) < 4 {
		t.Fatalf("packaged configurations: %v", files)
	}
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if problems := schemaCheck(schema, yamlToJSONValue(t, data), ""); len(problems) > 0 {
			t.Errorf("%s does not satisfy the schema:\n%s", file, strings.Join(problems, "\n"))
		}
	}
}

// TestSchemaRejectsMistakes is what an editor shows: typos, wrong types and
// values outside the allowed set or range.
func TestSchemaRejectsMistakes(t *testing.T) {
	schema := loadSchema(t)
	cases := map[string]string{
		"server:\n  prot: 9876\n":                                       "server.prot: unknown setting",
		"servr:\n  port: 1\n":                                           "servr: unknown setting",
		"server:\n  port: \"9876\"\n":                                   "server.port",
		"server:\n  port: 70000\n":                                      "above the maximum",
		"server:\n  readTimeout: soon\n":                                "server.readTimeout",
		"server:\n  readTimeout: -5\n":                                  "server.readTimeout",
		"logging:\n  level: loud\n":                                     "logging.level",
		"browser:\n  source: remote\n":                                  "browser.source",
		"browser:\n  poolSize: 2.5\n":                                   "browser.poolSize",
		"limits:\n  guards:\n    minFreeDiskPercent: 150\n":             "above the maximum",
		"limits:\n  breaker:\n    failureRatio: 0\n":                    "is not above",
		"logging:\n  sampling:\n    slowRate: 2\n":                      "above the maximum",
		"security:\n  keys:\n    - name: ci\n      scopes: [root]\n":    "security.keys[0].scopes[0]",
		"security:\n  keys:\n    - name: ci\n      hash: abc\n":         "security.keys[0].hash",
		"security:\n  keys:\n    - name: ci\n      secret: x\n":         "security.keys[0].secret: unknown setting",
		"security:\n  keys:\n    - name: \"bad name\"\n":                "security.keys[0].name",
		"security:\n  tenants:\n    - name: t\n      scopes: [admin]\n": "security.tenants[0].scopes[0]",
		"security:\n  urlPolicy:\n    allowedHosts: example.com\n":      "security.urlPolicy.allowedHosts",
		"telemetry:\n  tracing:\n    exporter: jaeger\n":                "telemetry.tracing.exporter",
	}
	for doc, want := range cases {
		problems := schemaCheck(schema, yamlToJSONValue(t, []byte(doc)), "")
		if len(problems) == 0 || !strings.Contains(strings.Join(problems, "\n"), want) {
			t.Errorf("%q: want a problem mentioning %q, got %v", doc, want, problems)
		}
	}
	// And valid forms pass: durations as text or milliseconds, null sections.
	for _, doc := range []string{
		"server:\n  readTimeout: 1m30s\n  idleTimeout: 2500\n",
		"security:\n  keys:\n  tenants: null\n",
		"limits:\n  guards:\n    paths: [/var/lib/uploads]\n",
		"security:\n  keys:\n    - name: ci@example\n      hash: sha256:" + strings.Repeat("a", 64) + "\n      scopes: [capture, admin]\n      expiresAt: 2027-01-01T00:00:00Z\n      metadata: {team: qa}\n",
	} {
		if problems := schemaCheck(schema, yamlToJSONValue(t, []byte(doc)), ""); len(problems) > 0 {
			t.Errorf("%q: %v", doc, problems)
		}
	}
}

// constraint is a setting the schema restricts, found by walking it.
type constraint struct {
	path string
	node map[string]any
}

func schemaConstraints(node map[string]any, path string, out *[]constraint) {
	props, _ := node["properties"].(map[string]any)
	names := make([]string, 0, len(props))
	for name := range props {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		child := props[name].(map[string]any)
		p := name
		if path != "" {
			p = path + "." + name
		}
		if child["properties"] != nil {
			schemaConstraints(child, p, out)
			continue
		}
		if child["items"] != nil {
			continue // lists of objects and scalars are covered by the tests above
		}
		if child["enum"] != nil || child["minimum"] != nil && child["type"] != nil && !reflect.DeepEqual(child["type"], []any{"string", "number"}) || child["maximum"] != nil || child["exclusiveMinimum"] != nil {
			*out = append(*out, constraint{p, child})
		}
	}
}

// configWith returns the default configuration with settings changed, as a
// file would write them, decoded the strict way the loader does, and the
// result of validating it.
func configWith(t *testing.T, edits map[string]any) (*Config, error) {
	t.Helper()
	raw, err := json.Marshal(Default())
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	for path, value := range edits {
		node := doc
		parts := strings.Split(path, ".")
		for _, p := range parts[:len(parts)-1] {
			node = node[p].(map[string]any)
		}
		node[parts[len(parts)-1]] = value
	}
	data, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	cfg := Default()
	if err := Unmarshal(cfg, data, ".json"); err != nil {
		return nil, err
	}
	return cfg, cfg.Validate()
}

// withPrerequisites returns the edits that change one restricted setting
// together with the settings Validate needs to look at it: a feature that is
// off is not checked, and a backend needs its own settings.
func withPrerequisites(path string, value any) map[string]any {
	edits := map[string]any{path: value}
	set := func(kv ...any) {
		for i := 0; i < len(kv); i += 2 {
			if _, ok := edits[kv[i].(string)]; !ok {
				edits[kv[i].(string)] = kv[i+1]
			}
		}
	}
	switch {
	case strings.HasPrefix(path, "logging.sampling."):
		set("logging.sampling.enabled", true)
	case strings.HasPrefix(path, "server.affinity."):
		set("server.affinity.cookie", "surfmonkey_node", "server.affinity.secure", true)
	case path == "jobs.queue.backend" && value == "redis":
		set("jobs.results.backend", "dir", "jobs.results.dir", "/tmp/results", "jobs.queue.redis.address", "localhost:6379")
	case path == "jobs.results.backend" && value == "dir":
		set("jobs.results.dir", "/tmp/results")
	case path == "jobs.results.backend" && value == "s3":
		set("jobs.results.s3.endpoint", "s3.example.com", "jobs.results.s3.bucket", "results", "jobs.results.s3.accessKey", "a", "jobs.results.s3.secretKey", "b")
	}
	return edits
}

// TestSchemaConstraintsMatchValidation keeps the schema honest: every value
// it allows for a restricted setting passes Validate, and the values just
// outside it do not. A constraint tag that disagrees with Validate fails
// here, in either direction.
func TestSchemaConstraintsMatchValidation(t *testing.T) {
	schema := loadSchema(t)
	var found []constraint
	schemaConstraints(schema, "", &found)
	if len(found) < 20 {
		t.Fatalf("only %d constrained settings found", len(found))
	}
	for _, c := range found {
		if enum, ok := c.node["enum"].([]any); ok {
			for _, e := range enum {
				if _, err := configWith(t, withPrerequisites(c.path, e)); err != nil {
					t.Errorf("%s: the schema allows %q but the configuration is refused: %v", c.path, e, err)
				}
			}
			if _, err := configWith(t, withPrerequisites(c.path, "not-a-"+filepath.Base(c.path))); err == nil {
				t.Errorf("%s: a value outside the enum is accepted", c.path)
			}
			continue
		}
		isInt := c.node["type"] == "integer"
		step := 1.0
		if !isInt {
			step = 0.01
		}
		var inside, outside []float64
		if min, ok := c.node["minimum"].(float64); ok {
			inside, outside = append(inside, min), append(outside, min-step)
		}
		if min, ok := c.node["exclusiveMinimum"].(float64); ok {
			inside, outside = append(inside, min+step), append(outside, min)
		}
		if max, ok := c.node["maximum"].(float64); ok {
			inside, outside = append(inside, max), append(outside, max+step)
		}
		for _, v := range inside {
			if _, err := configWith(t, withPrerequisites(c.path, v)); err != nil {
				t.Errorf("%s: the schema allows %v but the configuration is refused: %v", c.path, v, err)
			}
		}
		for _, v := range outside {
			// Settings that Validate bounds only on one side or not at
			// all are listed by the failure; the rest must refuse.
			if _, err := configWith(t, withPrerequisites(c.path, v)); err == nil {
				t.Errorf("%s: %v is outside the schema but the configuration is accepted", c.path, v)
			}
		}
	}
}

// TestSchemaMatchesDocumentedExamples validates every complete configuration
// shown in the documentation against the schema, so an example with a
// misspelled or removed setting fails the build.
func TestSchemaMatchesDocumentedExamples(t *testing.T) {
	schema := loadSchema(t)
	pages, _ := filepath.Glob("../../docs/src/content/docs/*/*.md")
	if len(pages) == 0 {
		t.Skip("documentation sources are not part of this checkout")
	}
	fence := regexp.MustCompile("(?s)```ya?ml[^\\n]*\\n(.*?)```")
	checked := 0
	for _, page := range pages {
		data, err := os.ReadFile(page)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range fence.FindAllStringSubmatch(string(data), -1) {
			block := m[1]
			var v any
			if yaml.Unmarshal([]byte(block), &v) != nil {
				continue // placeholders and fragments are not documents
			}
			top, ok := v.(map[string]any)
			if !ok || !looksLikeConfiguration(top) {
				continue
			}
			checked++
			if problems := schemaCheck(schema, yamlToJSONValue(t, []byte(block)), ""); len(problems) > 0 {
				t.Errorf("%s: an example does not satisfy the schema:\n%s\n---\n%s", page, strings.Join(problems, "\n"), block)
			}
		}
	}
	if checked < 10 {
		t.Fatalf("only %d configuration examples found in the documentation", checked)
	}
}

// looksLikeConfiguration reports whether a YAML block is a Surfmonkey
// configuration (its top-level keys are sections of the configuration)
// rather than a Kubernetes manifest, a compose file or an API payload.
func looksLikeConfiguration(top map[string]any) bool {
	sections := map[string]bool{"server": true, "browser": true, "sessions": true, "security": true, "limits": true, "jobs": true, "cache": true, "logging": true, "telemetry": true, "metrics": true, "dataDir": true}
	if len(top) == 0 {
		return false
	}
	for k := range top {
		if !sections[k] {
			return false
		}
	}
	return true
}
