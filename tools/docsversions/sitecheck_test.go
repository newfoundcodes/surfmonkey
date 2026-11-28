package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"testing"
)

// The server of the accessibility and Lighthouse checks (tools/sitecheck/serve.mjs) answers for versions.json, which assemble
// writes after those checks, with the manifest of a site that has no release. The pages ask for it, so what it says has to be what
// this tool writes for such a site, or the checks would run on a site that is not the one that is published.
func TestTheServerOfTheSiteChecksStandsInForTheManifestOfASiteWithNoRelease(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "sitecheck", "serve.mjs"))
	if err != nil {
		t.Fatal(err)
	}
	found := regexp.MustCompile(`(?m)^export const NO_RELEASES_MANIFEST = '(.*)\\n';$`).FindSubmatch(src)
	if found == nil {
		t.Fatal("tools/sitecheck/serve.mjs does not export NO_RELEASES_MANIFEST as one line of JSON in single quotes")
	}
	var standIn Manifest
	if err := json.Unmarshal(found[1], &standIn); err != nil {
		t.Fatalf("NO_RELEASES_MANIFEST is not a manifest: %v", err)
	}
	if want := NewManifest(Plan{}); !reflect.DeepEqual(standIn, want) {
		t.Errorf("the server of the checks says\n  %+v\nand the manifest of a site with no release is\n  %+v", standIn, want)
	}
}
