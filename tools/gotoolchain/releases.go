package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"go/version"
	"regexp"
	"strings"
)

// release is what is used of an entry of the list that go.dev/dl serves.
type release struct {
	Version string `json:"version"`
	Stable  bool   `json:"stable"`
}

// parseReleases reads the list. An entry that is not a Go version is an error, since a list that was changed under us is not one
// to act on.
func parseReleases(data []byte) ([]release, error) {
	var list []release
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, fmt.Errorf("not the JSON of go.dev/dl: %w", err)
	}
	if len(list) == 0 {
		return nil, errors.New("the list is empty")
	}
	for _, r := range list {
		if !versionText.MatchString(r.Version) || !version.IsValid(r.Version) {
			return nil, fmt.Errorf("%q is not a Go version", r.Version)
		}
	}
	return list, nil
}

// state is where a module stands against the releases of Go.
type state struct {
	Minimum     string `json:"minimum"`     // the go line of go.mod, as a Go version: go1.26.0
	Current     string `json:"current"`     // what the module is built with: its toolchain line, or the minimum
	Series      string `json:"series"`      // go1.26
	Latest      string `json:"latest"`      // the newest stable release of the series; empty when none is listed
	Behind      bool   `json:"behind"`      // the module is built with a release older than Latest
	Newest      string `json:"newest"`      // the newest stable release of any series
	NewSeries   string `json:"newSeries"`   // the newest series, when it is newer than the module's
	Unsupported bool   `json:"unsupported"` // no stable release of the series is listed: Go supports the two newest series only
}

var (
	goLine        = regexp.MustCompile(`(?m)^go[ \t]+([0-9]+\.[0-9]+(?:\.[0-9]+)?)[ \t]*$`)
	toolchainLine = regexp.MustCompile(`(?m)^toolchain[ \t]+(\S+)[ \t]*$`)
)

// analyze works out where the module of mod (the text of its go.mod) stands.
func analyze(mod string, releases []release) (state, error) {
	m := goLine.FindStringSubmatch(mod)
	if m == nil {
		return state{}, errors.New("go.mod has no go line")
	}
	st := state{Minimum: "go" + m[1]}
	st.Current = st.Minimum
	if t := toolchainLine.FindStringSubmatch(mod); t != nil {
		if t[1] != "local" && t[1] != "default" {
			if !versionText.MatchString(t[1]) || !version.IsValid(t[1]) {
				return state{}, fmt.Errorf("the toolchain line says %q, which is not a Go version", t[1])
			}
			st.Current = t[1]
		}
	}
	st.Series = version.Lang(st.Minimum)
	for _, r := range releases {
		if !r.Stable {
			continue
		}
		if st.Newest == "" || version.Compare(r.Version, st.Newest) > 0 {
			st.Newest = r.Version
		}
		if version.Lang(r.Version) == st.Series && (st.Latest == "" || version.Compare(r.Version, st.Latest) > 0) {
			st.Latest = r.Version
		}
	}
	st.Unsupported = st.Latest == ""
	st.Behind = st.Latest != "" && version.Compare(st.Latest, st.Current) > 0
	if st.Newest != "" && version.Compare(version.Lang(st.Newest), st.Series) > 0 {
		st.NewSeries = version.Lang(st.Newest)
	}
	return st, nil
}

// describe says it in words.
func (s state) describe() string {
	var b strings.Builder
	fmt.Fprintf(&b, "go.mod needs %s and is built with %s\n", s.Minimum, s.Current)
	switch {
	case s.Unsupported:
		fmt.Fprintf(&b, "no stable release of %s is listed: Go supports its two newest series only, and this one is no longer among them\n", s.Series)
	case s.Behind:
		fmt.Fprintf(&b, "the newest release of %s is %s: the build is behind it\n", s.Series, s.Latest)
	default:
		fmt.Fprintf(&b, "%s is the newest release of %s\n", s.Current, s.Series)
	}
	if s.NewSeries != "" {
		fmt.Fprintf(&b, "a newer series is out: %s (the newest release is %s); the least Go that the module needs is a decision, and not changed here\n", s.NewSeries, s.Newest)
	}
	return b.String()
}

// setToolchain returns mod with its toolchain line saying v: the line that is there, or a new one below the go line, where the go
// command puts it. Nothing else changes.
func setToolchain(mod, v string) (string, error) {
	if !versionText.MatchString(v) || !version.IsValid(v) {
		return "", fmt.Errorf("%q is not a Go version", v)
	}
	if loc := toolchainLine.FindStringSubmatchIndex(mod); loc != nil {
		return mod[:loc[2]] + v + mod[loc[3]:], nil
	}
	loc := goLine.FindStringIndex(mod)
	if loc == nil {
		return "", errors.New("go.mod has no go line")
	}
	end := loc[1]
	switch {
	case end == len(mod):
		// The go line is the last one and has no newline of its own.
		return mod + "\n\ntoolchain " + v + "\n", nil
	case end+1 == len(mod) || mod[end+1] == '\n':
		// The go line ends the file or a blank line follows it: the toolchain line goes between the two.
		return mod[:end+1] + "\ntoolchain " + v + "\n" + mod[end+1:], nil
	default:
		// Another directive follows at once: keep a blank line between the two.
		return mod[:end+1] + "\ntoolchain " + v + "\n\n" + mod[end+1:], nil
	}
}
