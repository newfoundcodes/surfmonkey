package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Tag is a tag of the repository and the commit it names.
type Tag struct {
	Name string
	SHA  string
}

// Version is a release whose documentation is published under its own address.
type Version struct {
	// ID is the name of the version in addresses and in the version switcher: v1 for every 1.x release.
	ID string `json:"id"`
	// Tag is the newest release of that major version, which the documentation is built from.
	Tag string `json:"tag"`
	// SHA is the commit of the tag, so that a cache of a build is not taken for the build of another commit.
	SHA string `json:"sha"`
	// Path is where the documentation of the version is served, from the root of the site.
	Path string `json:"path"`
}

// Plan is the versions to publish, the newest first, and a key that changes when any of them does.
type Plan struct {
	Versions []Version `json:"versions"`
	Key      string    `json:"key"`
}

// stable is a tag of a release: v1.4.2. A tag with a suffix (v1.5.0-rc.1) is a pre-release, and a tag that is anything else is no
// release of this project.
var stable = regexp.MustCompile(`^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)

type release struct {
	tag                 Tag
	major, minor, patch int
}

// Select chooses the versions to publish from the tags of the repository: the newest stable release of each major version from
// minMajor on, and of those the max newest majors. The documentation of a version tracks the newest release of its major, since a
// release of the same major does not break what the page said; v1 is the documentation of 1.4.2 until 1.4.3 is released.
func Select(tags []Tag, minMajor, max int) Plan {
	newest := map[int]release{}
	for _, tag := range tags {
		m := stable.FindStringSubmatch(tag.Name)
		if m == nil {
			continue
		}
		r := release{tag: tag}
		r.major, _ = strconv.Atoi(m[1])
		r.minor, _ = strconv.Atoi(m[2])
		r.patch, _ = strconv.Atoi(m[3])
		if r.major < minMajor {
			continue
		}
		if have, ok := newest[r.major]; ok && !newer(r, have) {
			continue
		}
		newest[r.major] = r
	}
	majors := make([]int, 0, len(newest))
	for major := range newest {
		majors = append(majors, major)
	}
	sort.Sort(sort.Reverse(sort.IntSlice(majors)))
	if max > 0 && len(majors) > max {
		majors = majors[:max]
	}
	plan := Plan{Versions: []Version{}}
	h := sha256.New()
	fmt.Fprintf(h, "docsversions/%d\n", manifestSchema)
	for _, major := range majors {
		r := newest[major]
		v := Version{ID: fmt.Sprintf("v%d", major), Tag: r.tag.Name, SHA: r.tag.SHA, Path: fmt.Sprintf("/v%d/", major)}
		plan.Versions = append(plan.Versions, v)
		fmt.Fprintf(h, "%s %s %s\n", v.ID, v.Tag, v.SHA)
	}
	plan.Key = hex.EncodeToString(h.Sum(nil))
	return plan
}

// newer reports whether a is a later release than b of the same major version.
func newer(a, b release) bool {
	if a.minor != b.minor {
		return a.minor > b.minor
	}
	return a.patch > b.patch
}

// runGit runs git in dir; the tests replace it.
var runGit = func(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

// ListTags reads the release-looking tags of the repository in dir with the commit that each names (an annotated tag is followed
// to its commit).
func ListTags(ctx context.Context, dir string) ([]Tag, error) {
	out, err := runGit(ctx, dir, "for-each-ref", "--format=%(refname:strip=2) %(objectname) %(*objectname)", "refs/tags/v*")
	if err != nil {
		return nil, err
	}
	return parseTags(string(out)), nil
}

// parseTags reads the lines of ListTags: the name, the object and, for an annotated tag, the commit that it points at.
func parseTags(text string) []Tag {
	var tags []Tag
	for _, line := range strings.Split(text, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		sha := fields[1]
		if len(fields) >= 3 {
			sha = fields[2]
		}
		tags = append(tags, Tag{Name: fields[0], SHA: sha})
	}
	return tags
}
