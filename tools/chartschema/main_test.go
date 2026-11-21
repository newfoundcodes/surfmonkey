package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// repoRoot is the repository root, two levels above this package.
const repoRoot = "../.."

// TestCommittedSchemaIsFresh is the drift guard: the chart's schema embeds the
// configuration schema, so changing a configuration key without regenerating
// the chart would let the chart reject (or accept) the wrong keys.
func TestCommittedSchemaIsFresh(t *testing.T) {
	want, err := generate(repoRoot)
	if err != nil {
		t.Fatal(err)
	}
	have, err := os.ReadFile(filepath.Join(repoRoot, outputPath))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(have, want) {
		t.Fatalf("%s is stale; run `make chart-schema`", outputPath)
	}
}

func TestEmbedStripsDocumentKeywordsAndMarkdown(t *testing.T) {
	cfg := `{
	  "$schema": "http://json-schema.org/draft-07/schema#",
	  "$id": "https://example.test/config.schema.json",
	  "title": "Surfmonkey configuration",
	  "type": "object",
	  "additionalProperties": false,
	  "properties": {
	    "server": {
	      "type": ["object", "null"],
	      "description": "HTTP <server> & friends.",
	      "markdownDescription": "HTTP server.\n\n` + "`SURFMONKEY_SERVER_*`" + `",
	      "properties": {"port": {"type": "integer", "maximum": 65535, "markdownDescription": "x"}}
	    }
	  }
	}`
	tmpl := `{
  "properties": {
    "slots": { "type": "integer" },
    "config": "@config@"
  }
}
`
	out, err := build([]byte(tmpl), []byte(cfg))
	if err != nil {
		t.Fatal(err)
	}
	if !json.Valid(out) {
		t.Fatalf("not valid JSON:\n%s", out)
	}
	s := string(out)
	for _, gone := range []string{"markdownDescription", "$schema", "$id", "Surfmonkey configuration", "@config@"} {
		if strings.Contains(s, gone) {
			t.Errorf("%q is still in the output:\n%s", gone, s)
		}
	}
	for _, kept := range []string{`"additionalProperties": false`, `"maximum": 65535`, `HTTP <server> & friends.`, `"slots"`} {
		if !strings.Contains(s, kept) {
			t.Errorf("%q is missing from the output:\n%s", kept, s)
		}
	}
	var parsed struct {
		Properties struct {
			Config struct {
				Type        string `json:"type"`
				Description string `json:"description"`
			} `json:"config"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(out, &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed.Properties.Config.Type != "object" || parsed.Properties.Config.Description != configDescription {
		t.Errorf("config property = %+v", parsed.Properties.Config)
	}
	again, err := build([]byte(tmpl), []byte(cfg))
	if err != nil || !bytes.Equal(out, again) {
		t.Errorf("the output is not deterministic (err %v)", err)
	}
	if !strings.HasSuffix(s, "}\n") {
		t.Errorf("the output must end with a newline: %q", s[len(s)-5:])
	}
}

func TestBuildNeedsExactlyOnePlaceholder(t *testing.T) {
	cfg := []byte(`{"type":"object"}`)
	for name, tmpl := range map[string]string{
		"none": `{"properties":{}}`,
		"two":  `{"a":"@config@","b":"@config@"}`,
	} {
		if _, err := build([]byte(tmpl), cfg); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestTemplateIsValidJSONWithOnePlaceholder(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(repoRoot, templatePath))
	if err != nil {
		t.Fatal(err)
	}
	if !json.Valid(data) {
		t.Fatal("the template is not valid JSON")
	}
	if n := bytes.Count(data, []byte(placeholder)); n != 1 {
		t.Fatalf("placeholder count = %d", n)
	}
}
