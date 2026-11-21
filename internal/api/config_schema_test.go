package api

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/newfoundcodes/surfmonkey/internal/config"
)

// TestConfigSchemaRoute serves the schema of the running version without
// credentials, like the OpenAPI document next to it.
func TestConfigSchemaRoute(t *testing.T) {
	srv := newTestServer(t, func(c *config.Config) { c.Security.APIKeys = []string{"user-key-12345"} })
	h := srv.Handler()
	rec := do(t, h, "GET", "/config.schema.json", "", nil)
	if rec.Code != 200 {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/schema+json") {
		t.Fatalf("content type %q", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "public") {
		t.Fatalf("cache control %q", cc)
	}
	var schema struct {
		ID         string                    `json:"$id"`
		Schema     string                    `json:"$schema"`
		Properties map[string]map[string]any `json:"properties"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &schema); err != nil {
		t.Fatal(err)
	}
	if schema.ID != config.SchemaURL || !strings.Contains(schema.Schema, "draft-07") || schema.Properties["server"] == nil || schema.Properties["limits"] == nil {
		t.Fatalf("schema: %+v", schema)
	}
	want, err := config.Schema()
	if err != nil {
		t.Fatal(err)
	}
	if rec.Body.String() != string(want) {
		t.Fatal("the served schema differs from config.Schema()")
	}
	root := do(t, h, "GET", "/", "", nil)
	if !strings.Contains(root.Body.String(), "/config.schema.json") {
		t.Fatalf("root descriptor does not link the schema: %s", root.Body.String())
	}
}
