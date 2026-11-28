package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Check holds an assembled site to what the pages of every version rely on, and returns what is wrong with it: versions.json
// that parses and agrees with the folders, a page for every version, and a /latest/ that is there when there is a release and
// not when there is none.
func Check(site string) []string {
	var problems []string
	add := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }

	data, err := os.ReadFile(filepath.Join(site, "versions.json"))
	if err != nil {
		return []string{"versions.json is missing: " + err.Error()}
	}
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return []string{"versions.json is not JSON of a manifest: " + err.Error()}
	}
	if m.Schema != manifestSchema {
		add("versions.json has schema %d, and the pages read schema %d", m.Schema, manifestSchema)
	}
	if !isFile(filepath.Join(site, "index.html")) {
		add("the site has no index.html")
	}
	if len(m.Versions) == 0 || m.Versions[0].ID != developmentID || m.Versions[0].Kind != kindDevelopment || m.Versions[0].Path != "/" {
		add("the first version is not the development documentation at /")
	}
	seen := map[string]bool{}
	var releases []Entry
	for _, e := range m.Versions {
		if seen[e.ID] {
			add("%s is listed twice", e.ID)
		}
		seen[e.ID] = true
		if e.Kind != kindRelease {
			continue
		}
		releases = append(releases, e)
		if !idPattern.MatchString(e.ID) {
			add("%q is not the id of a release", e.ID)
			continue
		}
		if e.Path != "/"+e.ID+"/" {
			add("%s is at %q, not /%s/", e.ID, e.Path, e.ID)
		}
		if e.Release == "" {
			add("%s does not say which release it is", e.ID)
		}
		if !isFile(filepath.Join(site, e.ID, "index.html")) {
			add("%s is listed and has no %s/index.html", e.ID, e.ID)
		}
	}
	switch {
	case len(releases) == 0 && m.Latest != "":
		add("latest is %s and there is no release", m.Latest)
	case len(releases) > 0 && m.Latest != releases[0].ID:
		add("latest is %q, and the newest release is %s", m.Latest, releases[0].ID)
	}
	latest := filepath.Join(site, "latest")
	switch {
	case len(releases) == 0 && exists(latest):
		add("there is a /latest/ and no release for it to go to")
	case len(releases) > 0:
		b, err := os.ReadFile(filepath.Join(latest, "index.html"))
		switch {
		case err != nil:
			add("there is no /latest/index.html")
		case !strings.Contains(string(b), "/"+releases[0].ID+"/"):
			add("/latest/ does not go to /%s/", releases[0].ID)
		}
	}
	sort.Strings(problems)
	return problems
}
