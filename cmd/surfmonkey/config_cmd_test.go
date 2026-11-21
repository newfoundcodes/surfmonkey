package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/newfoundcodes/surfmonkey/internal/config"
)

func TestConfigSchemaCommand(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run([]string{"config", "schema"}, &out, &errOut); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	var schema map[string]any
	if err := json.Unmarshal(out.Bytes(), &schema); err != nil {
		t.Fatalf("not JSON: %v", err)
	}
	if schema["$id"] != config.SchemaURL {
		t.Fatalf("$id %v", schema["$id"])
	}
	want, _ := config.Schema()
	if out.String() != string(want) {
		t.Fatal("config schema differs from config.Schema()")
	}
	// -o writes the file and reports it.
	path := filepath.Join(t.TempDir(), "config.schema.json")
	out.Reset()
	if code := run([]string{"config", "schema", "-o", path}, &out, &errOut); code != 0 || !strings.Contains(out.String(), "wrote "+path) {
		t.Fatalf("-o: exit %d %q %s", code, out.String(), errOut.String())
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != string(want) {
		t.Fatalf("file: %v", err)
	}
}

func TestConfigInitNamesTheSchema(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run([]string{"config", "init"}, &out, &errOut); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	first, _, _ := strings.Cut(out.String(), "\n")
	if first != config.SchemaHeader {
		t.Fatalf("first line %q", first)
	}
	// The document still loads and validates.
	path := filepath.Join(t.TempDir(), "surfmonkey.yaml")
	if err := os.WriteFile(path, out.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := config.Load(path, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
}
