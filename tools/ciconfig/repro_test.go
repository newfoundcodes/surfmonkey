package ciconfig_test

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// The reproducible build workflow builds the commit on four kinds of runner and twice on one of them, and says whether the
// bytes are the same. These are the rules that keep it saying so about what a release is built with, and keep it from asking for
// more than it needs. tools/repro tests what its commands do.

const reproWorkflow = "reproducible-build.yml"

func reproducible(t *testing.T) workflow {
	t.Helper()
	w, ok := workflows(t)[reproWorkflow]
	if !ok {
		t.Fatalf("no workflow %s", reproWorkflow)
	}
	return w
}

func TestTheReproducibleBuildOnlyReads(t *testing.T) {
	w := reproducible(t)
	perms, ok := w.Permissions.(map[string]any)
	if !ok || len(perms) != 1 || perms["contents"] != "read" {
		t.Errorf("the permissions of the workflow are %v, and should be contents: read and nothing else", w.Permissions)
	}
	for id, j := range w.Jobs {
		if j.Permissions != nil {
			t.Errorf("job %s sets permissions %v; nothing that it does writes to the repository", id, j.Permissions)
		}
	}
}

// onPaths are the path filters of an event.
func onPaths(t *testing.T, w workflow, event string) []string {
	t.Helper()
	trigger, ok := w.On[event].(map[string]any)
	if !ok {
		t.Fatalf("the workflow does not run on %s with a filter", event)
	}
	list, _ := trigger["paths"].([]any)
	paths := make([]string, 0, len(list))
	for _, p := range list {
		paths = append(paths, fmt.Sprint(p))
	}
	sort.Strings(paths)
	return paths
}

func TestTheReproducibleBuildRunsWhenWhatItBuildsWithChanges(t *testing.T) {
	w := reproducible(t)
	push, pull := onPaths(t, w, "push"), onPaths(t, w, "pull_request")
	if strings.Join(push, "\n") != strings.Join(pull, "\n") {
		t.Errorf("a push and a pull request run on different changes:\n%v\n%v", push, pull)
	}
	have := map[string]bool{}
	for _, p := range push {
		have[p] = true
		// A filter that matches nothing never runs.
		static := strings.TrimSuffix(strings.TrimSuffix(p, "/**"), "/*")
		if _, err := os.Stat(filepath.Join(repo(t), filepath.FromSlash(static))); err != nil {
			t.Errorf("the path filter %q matches nothing: %v", p, err)
		}
	}
	// Every script that the build runs is something that a change to can make it differ.
	scripts := regexp.MustCompile(`scripts/[a-z0-9_.-]+\.sh`).FindAllString(commands(readFile(t, "scripts/build.sh")), -1)
	required := make([]string, 0, 9+len(scripts))
	required = append(required,
		"scripts/build.sh", "scripts/source-date.sh", "tools/repro/**", "go.mod", "go.sum", ".gitattributes",
		".github/workflows/"+reproWorkflow,
		// The list of the platforms that the script reads, and the package that the tool reads it with.
		"scripts/platforms", "tools/internal/platforms/**",
	)
	required = append(required, scripts...)
	for _, p := range required {
		if !have[p] {
			t.Errorf("a change to %s does not start the workflow; its filters are %v", p, push)
		}
	}
	for _, event := range []string{"schedule", "workflow_dispatch"} {
		if _, ok := w.On[event]; !ok {
			t.Errorf("the workflow does not run on %s, which is how a new Go release is found", event)
		}
	}
}

// What every build stamps into a binary has to be something that the commit says. Both ways of building it, the script that
// makes the release and make, have to agree, and neither can take the time or the abbreviation of a hash from where it runs.
func TestEveryBuildStampsWhatTheCommitSaysAndNotTheClock(t *testing.T) {
	for _, file := range []string{"scripts/build.sh", "Makefile"} {
		text := commands(readFile(t, file))
		if !strings.Contains(text, "scripts/source-date.sh") {
			t.Errorf("%s does not take the date of a build from scripts/source-date.sh", file)
		}
		if regexp.MustCompile(`\bdate\s+-u\b`).MatchString(text) {
			t.Errorf("%s stamps the time of the build: it differs every time it runs", file)
		}
		if strings.Contains(text, "--short") {
			t.Errorf("%s abbreviates the commit with --short, whose length grows with the size of the repository: two checkouts of one commit would build different files", file)
		}
	}
}

// hostRunners are the runner labels of the matrix of a job.
func hostRunners(t *testing.T, j job) []string {
	t.Helper()
	matrix, _ := j.Strategy["matrix"].(map[string]any)
	include, _ := matrix["include"].([]any)
	var runners []string
	for _, entry := range include {
		if m, ok := entry.(map[string]any); ok {
			runners = append(runners, fmt.Sprint(m["runner"]))
		}
	}
	sort.Strings(runners)
	return runners
}

func TestTheHostsAreTheOnesThatTheBrowserArchivesAreRebuiltOn(t *testing.T) {
	builds := hostRunners(t, reproducible(t).Jobs["host"])
	archives := hostRunners(t, workflows(t)["reproducible-bundles.yml"].Jobs["rebuild"])
	if len(builds) < 4 {
		t.Errorf("the binaries are built on %v; the claim is that no machine of the four kinds matters", builds)
	}
	if strings.Join(builds, " ") != strings.Join(archives, " ") {
		t.Errorf("the binaries are built on %v and the archives are rebuilt on %v; what is claimed of one is claimed of the other", builds, archives)
	}
}

func TestEveryHostBuildIsComparedWithTheOthers(t *testing.T) {
	w := reproducible(t)
	if w.Jobs["same"].Needs != "host" {
		t.Errorf("the comparison needs %v, and has to wait for every host", w.Jobs["same"].Needs)
	}
	uploads := ""
	for _, s := range w.Jobs["host"].Steps {
		if strings.HasPrefix(s.Uses, "actions/upload-artifact@") {
			uploads, _ = s.With["name"].(string)
		}
	}
	downloads := ""
	for _, s := range w.Jobs["same"].Steps {
		if strings.HasPrefix(s.Uses, "actions/download-artifact@") {
			downloads, _ = s.With["pattern"].(string)
		}
	}
	if !strings.HasPrefix(uploads, "build-") || downloads != "build-*" {
		t.Errorf("the hosts upload %q and the comparison downloads %q: some report would not be compared", uploads, downloads)
	}
}

func TestOnlyTheWeeklyAndManualRunsEmbedTheBrowser(t *testing.T) {
	w := reproducible(t)
	for id, j := range w.Jobs {
		embeds := false
		for _, s := range j.Steps {
			embeds = embeds || regexp.MustCompile(`tools/repro (check|build)\b.*-bundled`).MatchString(commands(s.Run))
		}
		switch {
		case !embeds:
			continue
		case !strings.Contains(j.If, "schedule") || !strings.Contains(j.If, "workflow_dispatch") || strings.Contains(j.If, "pull_request") || strings.Contains(j.If, "push"):
			t.Errorf("job %s embeds the browser, which downloads some 100 MB and packs it twice, and runs on %q: it is for the weekly and the manual runs", id, j.If)
		}
	}
	if w.Jobs["bundled"].If == "" {
		t.Error("the job that builds with the browser has no condition")
	}
}

func TestNoJobOfTheReproducibleBuildKeepsABuildCacheThatItWillNotUse(t *testing.T) {
	// Every build has a cache of its own, so that nothing that the other compiled is reused.
	steps := 0
	for id, j := range reproducible(t).Jobs {
		for _, s := range j.Steps {
			if !strings.HasPrefix(s.Uses, "actions/setup-go@") {
				continue
			}
			steps++
			if s.With["cache"] != false {
				t.Errorf("job %s restores and saves a cache of Go builds that no build of it reads (cache: %v)", id, s.With["cache"])
			}
		}
	}
	if steps == 0 {
		t.Error("no job sets up Go")
	}
}

func TestTheBuildsThatDifferAreKeptOnlyWhenTheyDo(t *testing.T) {
	kept := 0
	for id, j := range reproducible(t).Jobs {
		for _, s := range j.Steps {
			if !strings.HasPrefix(s.Uses, "actions/upload-artifact@") || id == "host" {
				continue
			}
			kept++
			if s.If != "failure()" {
				t.Errorf("job %s uploads binaries on %q; they are for a build that failed, and are some 150 MB", id, s.If)
			}
			if days, _ := s.With["retention-days"].(int); days < 1 || days > 14 {
				t.Errorf("job %s keeps them for %v days, and is for a look at what differs", id, s.With["retention-days"])
			}
		}
	}
	if kept != 2 {
		t.Errorf("%d steps keep builds that differ, and the two builds of one commit are the ones that should", kept)
	}
}
