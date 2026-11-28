package main

import (
	"encoding/json"
	"strings"
)

// manifestSchema is the version of the format of versions.json, which pages that were built long ago read.
const manifestSchema = 1

const (
	kindDevelopment = "development"
	kindRelease     = "release"
	// developmentID is the documentation of the main branch, which is what the root of the site serves.
	developmentID = "next"
)

// Entry is a version that the switcher offers.
type Entry struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	Path    string `json:"path"`
	Release string `json:"release,omitempty"`
}

// Manifest is versions.json, in the root of the site: what the version switcher of every page, of every version, reads to know
// which versions there are, so that a page that was built before a release still offers it.
type Manifest struct {
	Schema int `json:"schema"`
	// Latest is the version that /latest/ goes to, the newest release; empty while there is none.
	Latest   string  `json:"latest,omitempty"`
	Versions []Entry `json:"versions"`
}

// NewManifest lists the development documentation, which is at the root, and then the releases, the newest first.
func NewManifest(plan Plan) Manifest {
	m := Manifest{Schema: manifestSchema, Versions: []Entry{{ID: developmentID, Kind: kindDevelopment, Path: "/"}}}
	for _, v := range plan.Versions {
		m.Versions = append(m.Versions, Entry{ID: v.ID, Kind: kindRelease, Path: v.Path, Release: strings.TrimPrefix(v.Tag, "v")})
	}
	if len(plan.Versions) > 0 {
		m.Latest = plan.Versions[0].ID
	}
	return m
}

// JSON is the file, indented and ended by a newline.
func (m Manifest) JSON() ([]byte, error) {
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}
