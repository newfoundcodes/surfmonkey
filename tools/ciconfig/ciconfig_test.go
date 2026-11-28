package ciconfig_test

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"

	"gopkg.in/yaml.v3"
)

// workflow is the part of a workflow file that these tests read.
type workflow struct {
	On   map[string]any    `yaml:"on"`
	Env  map[string]string `yaml:"env"`
	Jobs map[string]job    `yaml:"jobs"`
}

type job struct {
	Uses     string         `yaml:"uses"`
	Steps    []step         `yaml:"steps"`
	Strategy map[string]any `yaml:"strategy"`
}

type step struct {
	Name string            `yaml:"name"`
	Uses string            `yaml:"uses"`
	Run  string            `yaml:"run"`
	Env  map[string]string `yaml:"env"`
	With map[string]any    `yaml:"with"`
}

func repo(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "go.mod")); err != nil {
		t.Fatalf("the repository is not two folders up from the test: %v", err)
	}
	return dir
}

var (
	readOnce sync.Once
	readAll  map[string]workflow
)

// workflows reads every workflow of the repository by file name.
func workflows(t *testing.T) map[string]workflow {
	t.Helper()
	readOnce.Do(func() { readAll = readWorkflows(t) })
	return readAll
}

func readWorkflows(t *testing.T) map[string]workflow {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(repo(t), ".github", "workflows", "*.yml"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no workflows found: %v", err)
	}
	all := make(map[string]workflow, len(files))
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var w workflow
		if err := yaml.Unmarshal(b, &w); err != nil {
			t.Fatalf("%s: %v", filepath.Base(f), err)
		}
		all[filepath.Base(f)] = w
	}
	return all
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

const cacheAction = "./.github/actions/cache-browsers"

// fetches matches what downloads the archive of the embedded browser: the tool that fetches it, the script that builds
// every target with it and the make targets that go through either.
var fetches = regexp.MustCompile(`tools/bundle fetch|scripts/build\.sh|make (build|install|bundle|bundle-all|deb|rpm)(\s|$)`)

// commands is the script of a step without the lines that only talk about commands.
func commands(script string) string {
	var keep []string
	for _, line := range strings.Split(script, "\n") {
		if !strings.HasPrefix(strings.TrimSpace(line), "#") {
			keep = append(keep, line)
		}
	}
	return strings.Join(keep, "\n")
}

// downloadsABrowser reports whether a step downloads an embedded browser. A build with SLIM set embeds none.
func downloadsABrowser(s step) bool {
	run := commands(s.Run)
	if !fetches.MatchString(run) {
		return false
	}
	return s.Env["SLIM"] == "" && !strings.Contains(run, "SLIM=")
}

// notCached are the jobs that download a browser and do not use the cache, with the reason.
var notCached = map[string]string{
	"browser-update.yml": "the lock file is what these jobs change, so what they download is a build that no cache holds yet",
}

// A job that downloads the browser it embeds without the cache downloads some 100 MB every time it runs, on every pull
// request, on three systems.
func TestEveryJobThatDownloadsABrowserCachesIt(t *testing.T) {
	downloading := 0
	usedException := map[string]bool{}
	for _, file := range sortedKeys(workflows(t)) {
		w := workflows(t)[file]
		for _, id := range sortedKeys(w.Jobs) {
			j := w.Jobs[id]
			cachedAt := -1
			for i, s := range j.Steps {
				if s.Uses == cacheAction && cachedAt < 0 {
					cachedAt = i
				}
			}
			for i, s := range j.Steps {
				if !downloadsABrowser(s) {
					continue
				}
				downloading++
				if _, ok := notCached[file]; ok {
					usedException[file] = true
					continue
				}
				switch {
				case cachedAt < 0:
					t.Errorf("%s, job %s, step %q downloads a browser and the job has no step that uses %s", file, id, s.Name, cacheAction)
				case cachedAt > i:
					t.Errorf("%s, job %s, step %q downloads a browser before the step that restores the cache", file, id, s.Name)
				}
			}
		}
	}
	if downloading < 10 {
		t.Errorf("only %d steps that download a browser were found, so this test reads the workflows wrong", downloading)
	}
	for _, file := range sortedKeys(notCached) {
		if !usedException[file] {
			t.Errorf("%s is listed as a workflow whose downloads are not cached, and it downloads nothing: take it off the list", file)
		}
	}
}

// The rebuild of the archives checks that what is pinned is what the download makes; a cache in front of the download
// would let it check something older.
func TestTheRebuildOfTheArchivesStartsFromTheDownload(t *testing.T) {
	rebuilds := 0
	for _, file := range sortedKeys(workflows(t)) {
		w := workflows(t)[file]
		for _, id := range sortedKeys(w.Jobs) {
			j := w.Jobs[id]
			reproduces, caches := false, false
			for _, s := range j.Steps {
				reproduces = reproduces || strings.Contains(commands(s.Run), "tools/bundle reproduce")
				caches = caches || s.Uses == cacheAction
			}
			if reproduces {
				rebuilds++
				if caches {
					t.Errorf("%s, job %s rebuilds the browser archives and restores a cache of downloads", file, id)
				}
			}
		}
	}
	if rebuilds == 0 {
		t.Error("no job that rebuilds the browser archives was found")
	}
}

func readFile(t *testing.T, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(repo(t), filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// The key is what makes a cache safe to restore: a new pin is a new cache, and an older one is never put in its place.
func TestTheCacheIsKeyedOnTheLockFileAlone(t *testing.T) {
	action := readFile(t, ".github/actions/cache-browsers/action.yml")
	const lock = "internal/bundled/browsers.lock.json"
	if _, err := os.Stat(filepath.Join(repo(t), filepath.FromSlash(lock))); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(action, "hashFiles('"+lock+"')") {
		t.Errorf("the key of the cache is not the hash of %s", lock)
	}
	if strings.Contains(action, "restore-keys") {
		t.Error("restore-keys would restore the downloads of an older pin when the lock file changes")
	}
	if !regexp.MustCompile(`(?m)^\s+path: \.bundle-cache$`).MatchString(action) {
		t.Error("the cache does not keep .bundle-cache, where tools/bundle keeps what it downloads")
	}
}

// One place decides the key and the folder, so a step that caches the folder by hand is a second opinion.
func TestNoWorkflowCachesTheBrowserArchivesByHand(t *testing.T) {
	for _, file := range sortedKeys(workflows(t)) {
		w := workflows(t)[file]
		for _, id := range sortedKeys(w.Jobs) {
			for _, s := range w.Jobs[id].Steps {
				if !strings.HasPrefix(s.Uses, "actions/cache") {
					continue
				}
				if p, _ := s.With["path"].(string); strings.Contains(p, ".bundle-cache") {
					t.Errorf("%s, job %s caches .bundle-cache by hand: use %s", file, id, cacheAction)
				}
			}
		}
	}
}

// Where a workflow names the folder, it is the one that the cache keeps.
func TestTheBundleCacheFolderIsTheSameEverywhere(t *testing.T) {
	const want = "${{ github.workspace }}/.bundle-cache"
	seen := 0
	for _, file := range sortedKeys(workflows(t)) {
		if got, ok := workflows(t)[file].Env["SURFMONKEY_BUNDLE_CACHE"]; ok {
			seen++
			if got != want {
				t.Errorf("%s sets SURFMONKEY_BUNDLE_CACHE to %q, and the cache keeps %q", file, got, want)
			}
		}
	}
	if seen == 0 {
		t.Error("no workflow sets SURFMONKEY_BUNDLE_CACHE, so this test reads the workflows wrong")
	}
	if action := readFile(t, ".github/actions/cache-browsers/action.yml"); !strings.Contains(action, `"SURFMONKEY_BUNDLE_CACHE=${WORKSPACE}/.bundle-cache"`) {
		t.Error("the cache action does not tell the steps after it where the folder is")
	}
}

// matrixValues lists the values that the entries of a job's matrix give to key.
func matrixValues(j job, key string) []string {
	matrix, _ := j.Strategy["matrix"].(map[string]any)
	include, _ := matrix["include"].([]any)
	var values []string
	for _, e := range include {
		if entry, ok := e.(map[string]any); ok {
			if v, ok := entry[key].(string); ok {
				values = append(values, v)
			}
		}
	}
	return values
}

// The canary is the only thing that tries the full Chrome build and the oldest systems, and a nightly job that has
// lost its schedule, its flavour or one of its systems goes on being green.
func TestTheCanaryTriesTheFullChromeBuildAndTheOldestSystems(t *testing.T) {
	w, ok := workflows(t)["canary.yml"]
	if !ok {
		t.Fatal("there is no canary.yml")
	}
	if _, ok := w.On["schedule"]; !ok {
		t.Error("the canary does not run on a schedule")
	}

	flavour := false
	for _, s := range w.Jobs["chrome-flavour"].Steps {
		flavour = flavour || strings.Contains(commands(s.Run), "tools/bundle fetch --flavor chrome")
	}
	if !flavour {
		t.Error("the job chrome-flavour does not fetch the chrome flavour")
	}

	images := matrixValues(w.Jobs["old-system"], "image")
	docs := readFile(t, "docs/src/content/docs/getting-started/installation.md")
	for _, want := range []struct{ image, name string }{{"debian:11", "Debian 11"}, {"ubuntu:20.04", "Ubuntu 20.04"}} {
		found := false
		for _, image := range images {
			found = found || image == want.image
		}
		if !found {
			t.Errorf("the job old-system does not try %s (it tries %v)", want.image, images)
		}
		if !strings.Contains(docs, want.name) {
			t.Errorf("the installation page does not say that %s is the oldest system that is tried", want.name)
		}
	}
}
