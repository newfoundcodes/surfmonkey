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
	Name        string            `yaml:"name"`
	On          map[string]any    `yaml:"on"`
	Permissions any               `yaml:"permissions"`
	Env         map[string]string `yaml:"env"`
	Jobs        map[string]job    `yaml:"jobs"`
}

type job struct {
	If          string            `yaml:"if"`
	Env         map[string]string `yaml:"env"`
	Uses        string            `yaml:"uses"`
	Needs       any               `yaml:"needs"`
	Permissions any               `yaml:"permissions"`
	Steps       []step            `yaml:"steps"`
	Strategy    map[string]any    `yaml:"strategy"`
}

type step struct {
	ID   string            `yaml:"id"`
	If   string            `yaml:"if"`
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
// every target with it, the make targets that go through either and the check that builds with the script, with the browser.
var fetches = regexp.MustCompile(`tools/bundle fetch|scripts/build\.sh|make (build|install|bundle|bundle-all|deb|rpm)(\s|$)|tools/repro (check|build)\b[^\n]*-bundled`)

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

// writes reports whether a permissions block (a map of scopes, or write-all) gives any write access.
func writes(permissions any) bool {
	switch p := permissions.(type) {
	case string:
		return p == "write-all"
	case map[string]any:
		for _, level := range p {
			if level == "write" {
				return true
			}
		}
	}
	return false
}

// A workflow_run workflow runs from the default branch with a token that may write, after a run that may have been of a
// pull request from a fork. If it checked out what that run built, or put what it names (a branch name is written by
// whoever opened the pull request) into a script, the pull request would run with that token.
func TestNoWorkflowRunWorkflowRunsWhatThePullRequestWrote(t *testing.T) {
	followers := 0
	for name, w := range workflows(t) {
		if _, ok := w.On["workflow_run"]; !ok {
			continue
		}
		followers++
		for jobName, j := range w.Jobs {
			for _, s := range j.Steps {
				where := name + " " + jobName + " " + s.Name
				if strings.HasPrefix(s.Uses, "actions/checkout") {
					ref, _ := s.With["ref"].(string)
					repository, _ := s.With["repository"].(string)
					if strings.Contains(ref+repository, "workflow_run") || strings.Contains(ref, "pull_request") {
						t.Errorf("%s checks out what the run that it follows built: ref %q, repository %q", where, ref, repository)
					}
				}
				for _, text := range []string{s.Run, s.Name} {
					for _, field := range []string{"head_branch", "head_repository", "head_commit", "display_title", "pull_requests"} {
						if strings.Contains(text, "workflow_run."+field) {
							t.Errorf("%s uses workflow_run.%s, which the author of the pull request chooses, in a script", where, field)
						}
					}
				}
				for key, value := range s.Env {
					if strings.Contains(value, "workflow_run.head_branch") || strings.Contains(value, "workflow_run.head_repository") {
						t.Errorf("%s puts %s, which the author of the pull request chooses, into the variable %s", where, value, key)
					}
				}
			}
		}
	}
	if followers == 0 {
		t.Skip("no workflow follows another")
	}
}

// bench.yml runs the benchmarks of a pull request, which is to say its code: it can only read, and it has no secret to give.
// What it found goes to the pull request through bench-comment.yml, which follows it.
func TestTheBenchmarksOfAPullRequestRunWithNoRightToWrite(t *testing.T) {
	all := workflows(t)
	bench, ok := all["bench.yml"]
	if !ok {
		t.Fatal("there is no bench.yml")
	}
	if _, ok := bench.On["pull_request"]; !ok {
		t.Error("the benchmarks do not run on pull requests")
	}
	if _, ok := bench.On["pull_request_target"]; ok {
		t.Error("pull_request_target runs the workflow of the base with a token that may write: the code of a pull request must not run in it")
	}
	if writes(bench.Permissions) {
		t.Errorf("bench.yml may write: %v", bench.Permissions)
	}
	for name, j := range bench.Jobs {
		if writes(j.Permissions) {
			t.Errorf("the job %s of bench.yml may write: %v", name, j.Permissions)
		}
	}
	if text := readFile(t, ".github/workflows/bench.yml"); strings.Contains(text, "secrets.") {
		t.Error("bench.yml uses a secret, and it runs the code of pull requests from forks")
	}

	comment, ok := all["bench-comment.yml"]
	if !ok {
		t.Fatal("there is no bench-comment.yml")
	}
	run, _ := comment.On["workflow_run"].(map[string]any)
	followed, _ := run["workflows"].([]any)
	if len(followed) != 1 || followed[0] != bench.Name {
		t.Errorf("bench-comment.yml follows %v, not the workflow named %q", followed, bench.Name)
	}
	for _, j := range comment.Jobs {
		if p, ok := j.Permissions.(map[string]any); !ok || p["pull-requests"] != "write" || p["contents"] == "write" {
			t.Errorf("the comment job has the permissions %v: it needs pull-requests: write and nothing that writes code", j.Permissions)
		}
	}
}

// docs-preview.yml opens the site that a pull request built in a browser, and then comments on the pull request. They are two jobs,
// and the one that may write is the one that runs nothing that the pull request wrote and takes nothing from the other but a file
// that it reads as the untrusted input it is.
func TestTheDocsPreviewKeepsRenderingApartFromCommenting(t *testing.T) {
	all := workflows(t)
	docs, ok := all["docs.yml"]
	if !ok {
		t.Fatal("there is no docs.yml")
	}
	preview, ok := all["docs-preview.yml"]
	if !ok {
		t.Fatal("there is no docs-preview.yml")
	}
	run, _ := preview.On["workflow_run"].(map[string]any)
	followed, _ := run["workflows"].([]any)
	if len(followed) != 1 || followed[0] != docs.Name {
		t.Errorf("docs-preview.yml follows %v, not the workflow named %q", followed, docs.Name)
	}
	for _, trigger := range []string{"pull_request", "pull_request_target", "push"} {
		if _, ok := preview.On[trigger]; ok {
			t.Errorf("docs-preview.yml runs on %s: it only follows the Docs workflow, from the default branch", trigger)
		}
	}
	if p, ok := preview.Permissions.(map[string]any); !ok || len(p) != 0 {
		t.Errorf("docs-preview.yml has the permissions %v for every job: each job asks for its own", preview.Permissions)
	}
	if text := readFile(t, ".github/workflows/docs-preview.yml"); strings.Contains(text, "secrets.") {
		t.Error("docs-preview.yml uses a secret, and it opens what pull requests from forks wrote")
	}

	render, comment := preview.Jobs["render"], preview.Jobs["comment"]
	if len(render.Steps) == 0 || len(comment.Steps) == 0 {
		t.Fatal("docs-preview.yml has no render job and comment job")
	}

	if writes(render.Permissions) {
		t.Errorf("the render job may write: %v", render.Permissions)
	}
	for _, s := range render.Steps {
		where := "the render job, " + s.Name + s.Uses
		if strings.HasPrefix(s.Uses, "actions/checkout") && s.With["persist-credentials"] != false {
			t.Errorf("%s leaves the token of the job in the git configuration, where what is rendered could be written to read it", where)
		}
		script := commands(s.Run)
		if strings.Contains(script, "run.sh") || strings.Contains(script, "docspreview shoot") {
			for key, value := range s.Env {
				if key == "GH_TOKEN" || key == "GITHUB_TOKEN" || strings.Contains(value, "github.token") || strings.Contains(value, "secrets.") {
					t.Errorf("%s starts the browser with %s=%s in its environment", where, key, value)
				}
			}
		}
	}

	perms, _ := comment.Permissions.(map[string]any)
	if perms["pull-requests"] != "write" || perms["contents"] == "write" || perms["actions"] == "write" {
		t.Errorf("the comment job has the permissions %v: it needs pull-requests: write and nothing else that writes", comment.Permissions)
	}
	if needs, _ := comment.Needs.(string); needs != "render" {
		t.Errorf("the comment job needs %v, and not the render job alone", comment.Needs)
	}
	downloads := 0
	for _, s := range comment.Steps {
		where := "the comment job, " + s.Name + s.Uses
		if strings.HasPrefix(s.Uses, "browser-actions/") || strings.HasPrefix(s.Uses, "actions/setup-node") {
			t.Errorf("%s: the job that may write has no browser, and runs no script of the site", where)
		}
		if strings.HasPrefix(s.Uses, "actions/checkout") && (s.With["persist-credentials"] != false || s.With["ref"] != nil || s.With["repository"] != nil) {
			t.Errorf("%s: it checks out the default branch, with no credentials left behind", where)
		}
		if strings.HasPrefix(s.Uses, "actions/download-artifact") {
			downloads++
			if s.With["name"] != "docs-preview-manifest" || s.With["run-id"] != nil {
				t.Errorf("%s takes %v of run %v: it takes the manifest of its own run and nothing else", where, s.With["name"], s.With["run-id"])
			}
		}
		script := commands(s.Run)
		for _, forbidden := range []string{"run.sh", "docspreview shoot", "docspreview unpack", "docspreview pages", "docspreview files", "go build", "go test", "make ", "npm ", "tar "} {
			if strings.Contains(script, forbidden) {
				t.Errorf("%s runs %q, which only the render job does", where, forbidden)
			}
		}
	}
	if downloads != 1 {
		t.Errorf("the comment job downloads %d artifacts, and only the manifest is what it takes", downloads)
	}
}

// go-toolchain.yml writes to the repository: it opens a pull request. It does that on a schedule (or when a person starts it),
// never from something a pull request did, and what it puts into the pull request is go.mod and nothing else, whatever else the
// job left in the checkout.
func TestTheGoToolchainWorkflowChangesNothingButGoMod(t *testing.T) {
	w, ok := workflows(t)["go-toolchain.yml"]
	if !ok {
		t.Fatal("there is no go-toolchain.yml")
	}
	for trigger := range w.On {
		if trigger != "schedule" && trigger != "workflow_dispatch" {
			t.Errorf("go-toolchain.yml is started by %s: it has the right to write, so only a schedule or a person may start it", trigger)
		}
	}
	if writes(w.Permissions) {
		t.Errorf("the workflow gives every job the permissions %v: the job that opens the pull request asks for its own", w.Permissions)
	}
	pullRequests := 0
	for jobName, j := range w.Jobs {
		for _, s := range j.Steps {
			if !strings.HasPrefix(s.Uses, "peter-evans/create-pull-request@") {
				continue
			}
			pullRequests++
			if got, _ := s.With["add-paths"].(string); strings.TrimSpace(got) != "go.mod" {
				t.Errorf("%s opens a pull request with add-paths %q: it must be go.mod, which is all that the job is meant to change", jobName, got)
			}
			if token, _ := s.With["token"].(string); !strings.Contains(token, "github.token") {
				t.Errorf("%s opens a pull request with the token %q, which has no fallback to the default token", jobName, token)
			}
		}
	}
	if pullRequests != 1 {
		t.Errorf("the workflow opens %d pull requests, and should open one", pullRequests)
	}
}
