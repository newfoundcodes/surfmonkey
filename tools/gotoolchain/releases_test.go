package main

import (
	"os"
	"strings"
	"testing"
)

func readTestdata(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// stableList is a list of stable releases, in the order given.
func stableList(versions ...string) []release {
	list := make([]release, 0, len(versions))
	for _, v := range versions {
		list = append(list, release{Version: v, Stable: true})
	}
	return list
}

func TestParseReleasesReadsTheListOfGoDev(t *testing.T) {
	list, err := parseReleases(readTestdata(t, "releases.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0] != (release{"go1.27.2", true}) || list[1] != (release{"go1.26.5", true}) {
		t.Fatalf("got %+v", list)
	}
	all, err := parseReleases(readTestdata(t, "releases-all.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 9 || all[6] != (release{"go1.28rc1", false}) {
		t.Fatalf("the list with everything: got %+v", all)
	}
}

func TestParseReleasesRefusesWhatIsNotTheList(t *testing.T) {
	for name, in := range map[string]string{
		"not JSON":                  "<html>go.dev is down</html>",
		"an object":                 `{"version": "go1.26.1"}`,
		"empty":                     `[]`,
		"no version":                `[{"stable": true}]`,
		"no go prefix":              `[{"version": "1.26.1", "stable": true}]`,
		"a name on a second line":   `[{"version": "go1.26.1\nx", "stable": true}]`,
		"a toolchain with a suffix": `[{"version": "go1.26.1-rc1", "stable": true}]`,
		"a pre-release name":        `[{"version": "go1.26.1rc", "stable": false}]`,
		"a word":                    `[{"version": "gone", "stable": true}]`,
		"a good one and a bad one":  `[{"version": "go1.26.1", "stable": true}, {"version": "go1.x", "stable": true}]`,
	} {
		if list, err := parseReleases([]byte(in)); err == nil {
			t.Errorf("%s: accepted, as %+v", name, list)
		}
	}
}

func TestAnalyze(t *testing.T) {
	newest := stableList("go1.27.2", "go1.26.5")
	cases := []struct {
		name     string
		mod      string
		releases []release
		want     state
	}{
		{
			name:     "no toolchain line: built with the first release of the series",
			mod:      "module x\n\ngo 1.26.0\n",
			releases: newest,
			want: state{Minimum: "go1.26.0", Current: "go1.26.0", Series: "go1.26", Latest: "go1.26.5", Behind: true,
				Newest: "go1.27.2", NewSeries: "go1.27"},
		},
		{
			name:     "a toolchain line that is behind",
			mod:      "module x\n\ngo 1.26.0\n\ntoolchain go1.26.2\n",
			releases: newest,
			want: state{Minimum: "go1.26.0", Current: "go1.26.2", Series: "go1.26", Latest: "go1.26.5", Behind: true,
				Newest: "go1.27.2", NewSeries: "go1.27"},
		},
		{
			name:     "a toolchain line that is the newest",
			mod:      "module x\n\ngo 1.26.0\n\ntoolchain go1.26.5\n",
			releases: newest,
			want: state{Minimum: "go1.26.0", Current: "go1.26.5", Series: "go1.26", Latest: "go1.26.5",
				Newest: "go1.27.2", NewSeries: "go1.27"},
		},
		{
			name:     "a toolchain line that is ahead of a stale list is not moved back",
			mod:      "module x\n\ngo 1.26.0\n\ntoolchain go1.26.9\n",
			releases: newest,
			want: state{Minimum: "go1.26.0", Current: "go1.26.9", Series: "go1.26", Latest: "go1.26.5",
				Newest: "go1.27.2", NewSeries: "go1.27"},
		},
		{
			name:     "the newest series is the module's own",
			mod:      "module x\n\ngo 1.27.0\n",
			releases: newest,
			want:     state{Minimum: "go1.27.0", Current: "go1.27.0", Series: "go1.27", Latest: "go1.27.2", Behind: true, Newest: "go1.27.2"},
		},
		{
			name:     "toolchain default means no line",
			mod:      "module x\n\ngo 1.26.0\n\ntoolchain default\n",
			releases: newest,
			want: state{Minimum: "go1.26.0", Current: "go1.26.0", Series: "go1.26", Latest: "go1.26.5", Behind: true,
				Newest: "go1.27.2", NewSeries: "go1.27"},
		},
		{
			name:     "toolchain local means no line",
			mod:      "module x\n\ngo 1.26.0\n\ntoolchain local\n",
			releases: newest,
			want: state{Minimum: "go1.26.0", Current: "go1.26.0", Series: "go1.26", Latest: "go1.26.5", Behind: true,
				Newest: "go1.27.2", NewSeries: "go1.27"},
		},
		{
			name:     "a go line with no patch number is the series itself",
			mod:      "module x\n\ngo 1.26\n",
			releases: newest,
			want: state{Minimum: "go1.26", Current: "go1.26", Series: "go1.26", Latest: "go1.26.5", Behind: true,
				Newest: "go1.27.2", NewSeries: "go1.27"},
		},
		{
			name:     "a series that is no longer supported has no release in the list",
			mod:      "module x\n\ngo 1.24.0\n",
			releases: newest,
			want: state{Minimum: "go1.24.0", Current: "go1.24.0", Series: "go1.24", Unsupported: true,
				Newest: "go1.27.2", NewSeries: "go1.27"},
		},
		{
			name: "a list with everything: the release candidates are never taken, the newest of each series is found",
			mod:  "module x\n\ngo 1.26.0\n",
			releases: []release{
				{"go1.27.2", true}, {"go1.26.5", true}, {"go1.27.1", true}, {"go1.26.4", true}, {"go1.25.9", true},
				{"go1.28rc1", false}, {"go1.27rc2", false}, {"go1.26beta1", false},
			},
			want: state{Minimum: "go1.26.0", Current: "go1.26.0", Series: "go1.26", Latest: "go1.26.5", Behind: true,
				Newest: "go1.27.2", NewSeries: "go1.27"},
		},
		{
			name:     "only release candidates of the series are listed: nothing to move to",
			mod:      "module x\n\ngo 1.28.0\n",
			releases: []release{{"go1.28rc1", false}, {"go1.27.2", true}},
			want:     state{Minimum: "go1.28.0", Current: "go1.28.0", Series: "go1.28", Unsupported: true, Newest: "go1.27.2"},
		},
		{
			name:     "a go line among comments and other directives",
			mod:      "// go 1.20\nmodule x // go 1.19\n\nrequire y v1.0.0 // go 1.2\n\ngo 1.26.0   \n",
			releases: newest,
			want: state{Minimum: "go1.26.0", Current: "go1.26.0", Series: "go1.26", Latest: "go1.26.5", Behind: true,
				Newest: "go1.27.2", NewSeries: "go1.27"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := analyze(c.mod, c.releases)
			if err != nil {
				t.Fatal(err)
			}
			if got != c.want {
				t.Errorf("got  %+v\nwant %+v", got, c.want)
			}
		})
	}
}

func TestAnalyzeRefusesAGoModItDoesNotUnderstand(t *testing.T) {
	for name, mod := range map[string]string{
		"no go line":                    "module x\n",
		"a go line in a string":         "module x\n\nrequire y v1.0.0 // go 1.26.0\n",
		"a bad toolchain":               "module x\n\ngo 1.26.0\n\ntoolchain gone\n",
		"a toolchain with an injection": "module x\n\ngo 1.26.0\n\ntoolchain go1.26.1;rm\n",
		"an empty file":                 "",
	} {
		if st, err := analyze(mod, stableList("go1.26.5")); err == nil {
			t.Errorf("%s: accepted, as %+v", name, st)
		}
	}
}

func TestDescribe(t *testing.T) {
	cases := []struct {
		name string
		st   state
		want []string
		not  []string
	}{
		{
			name: "behind, with a newer series",
			st: state{Minimum: "go1.26.0", Current: "go1.26.0", Series: "go1.26", Latest: "go1.26.5", Behind: true,
				Newest: "go1.27.2", NewSeries: "go1.27"},
			want: []string{"needs go1.26.0 and is built with go1.26.0", "newest release of go1.26 is go1.26.5", "behind", "go1.27", "a decision"},
		},
		{
			name: "up to date",
			st:   state{Minimum: "go1.26.0", Current: "go1.26.5", Series: "go1.26", Latest: "go1.26.5", Newest: "go1.26.5"},
			want: []string{"go1.26.5 is the newest release of go1.26"},
			not:  []string{"behind", "newer series"},
		},
		{
			name: "unsupported",
			st:   state{Minimum: "go1.24.0", Current: "go1.24.0", Series: "go1.24", Unsupported: true, Newest: "go1.27.2", NewSeries: "go1.27"},
			want: []string{"no stable release of go1.24 is listed", "no longer"},
			not:  []string{"behind"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := c.st.describe()
			for _, w := range c.want {
				if !strings.Contains(got, w) {
					t.Errorf("missing %q in\n%s", w, got)
				}
			}
			for _, n := range c.not {
				if strings.Contains(got, n) {
					t.Errorf("unexpected %q in\n%s", n, got)
				}
			}
		})
	}
}

func TestSetToolchain(t *testing.T) {
	cases := []struct {
		name, mod, want string
	}{
		{
			name: "a new line goes below the go line, with a blank line on each side, as the go command writes it",
			mod:  "module x\n\ngo 1.26.0\n\nrequire y v1.0.0\n",
			want: "module x\n\ngo 1.26.0\n\ntoolchain go1.26.5\n\nrequire y v1.0.0\n",
		},
		{
			name: "the go line is the last line",
			mod:  "module x\n\ngo 1.26.0\n",
			want: "module x\n\ngo 1.26.0\n\ntoolchain go1.26.5\n",
		},
		{
			name: "the go line is the last line and has no newline",
			mod:  "module x\n\ngo 1.26.0",
			want: "module x\n\ngo 1.26.0\n\ntoolchain go1.26.5\n",
		},
		{
			name: "another directive follows at once",
			mod:  "module x\n\ngo 1.26.0\nrequire y v1.0.0\n",
			want: "module x\n\ngo 1.26.0\n\ntoolchain go1.26.5\n\nrequire y v1.0.0\n",
		},
		{
			name: "a line that is there is changed in place, and nothing else is",
			mod:  "module x\n\ngo 1.26.0\n\ntoolchain go1.26.2\n\nrequire y v1.0.0 // toolchain go1.1\n",
			want: "module x\n\ngo 1.26.0\n\ntoolchain go1.26.5\n\nrequire y v1.0.0 // toolchain go1.1\n",
		},
		{
			name: "a line with other spacing",
			mod:  "module x\n\ngo 1.26.0\n\ntoolchain\tgo1.26.2  \n",
			want: "module x\n\ngo 1.26.0\n\ntoolchain\tgo1.26.5  \n",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := setToolchain(c.mod, "go1.26.5")
			if err != nil {
				t.Fatal(err)
			}
			if got != c.want {
				t.Errorf("got\n%q\nwant\n%q", got, c.want)
			}
			// What was written is what the next run reads, and writing it again changes nothing.
			st, err := analyze(got, stableList("go1.26.5"))
			if err != nil {
				t.Fatal(err)
			}
			if st.Current != "go1.26.5" || st.Behind {
				t.Errorf("read back as %+v", st)
			}
			again, err := setToolchain(got, "go1.26.5")
			if err != nil || again != got {
				t.Errorf("a second write changed the file: %q, %v", again, err)
			}
		})
	}
}

func TestSetToolchainRefusesWhatIsNotAVersionAndWhatHasNoGoLine(t *testing.T) {
	for _, v := range []string{"", "1.26.5", "go1.26.5\ngo 1.1", "gone", "go1.26.5 // x", "local"} {
		if out, err := setToolchain("module x\n\ngo 1.26.0\n", v); err == nil {
			t.Errorf("%q accepted: %q", v, out)
		}
	}
	if out, err := setToolchain("module x\n", "go1.26.5"); err == nil {
		t.Errorf("a go.mod with no go line accepted: %q", out)
	}
}

// The go.mod of this module is the file that the workflow changes: the tool has to read it, and what it writes has to leave
// everything else in it as it is.
func TestTheGoModOfThisModuleIsUnderstood(t *testing.T) {
	mod, err := os.ReadFile("../../go.mod")
	if err != nil {
		t.Fatal(err)
	}
	list, err := parseReleases(readTestdata(t, "releases-all.json"))
	if err != nil {
		t.Fatal(err)
	}
	st, err := analyze(string(mod), list)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(st.Minimum, "go1.") || !strings.HasPrefix(st.Current, "go1.") || st.Series == "" {
		t.Fatalf("read as %+v", st)
	}
	out, err := setToolchain(string(mod), "go1.99.9")
	if err != nil {
		t.Fatal(err)
	}
	// Take the toolchain line out again, with the blank line that goes with it: that is the file that was read.
	if strings.Contains(string(mod), "\ntoolchain ") {
		t.Skip("go.mod has a toolchain line already: there is nothing to take out")
	}
	if got := strings.Replace(out, "\ntoolchain go1.99.9\n", "", 1); got != string(mod) {
		t.Errorf("the rest of go.mod changed:\n%s", got)
	}
}
