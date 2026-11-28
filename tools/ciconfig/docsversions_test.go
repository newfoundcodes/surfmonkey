package ciconfig_test

import (
	"strings"
	"testing"
)

// The documentation has a version for each stable release (tools/docsversions). What keeps that from going wrong is in the
// workflows: only a run that publishes plans versions, a release is built from its own tag and kept by the commit it was
// built from, the checks look at the build of the root before the versions are put together, and a stable release runs the
// docs workflow again, because that is what makes its version appear.

// needsOf is the jobs that a job waits for, however the workflow wrote them.
func needsOf(j job) []string {
	switch n := j.Needs.(type) {
	case string:
		return []string{n}
	case []any:
		var out []string
		for _, v := range n {
			if s, ok := v.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func contains(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

// stepIndex is the place of the step with the name, or -1.
func stepIndex(j job, name string) int {
	for i, s := range j.Steps {
		if s.Name == name {
			return i
		}
	}
	return -1
}

func TestAStableReleaseRunsTheDocsWorkflowOnMain(t *testing.T) {
	w, ok := workflows(t)["release.yml"]
	if !ok {
		t.Fatal("there is no release.yml")
	}
	j, ok := w.Jobs["docs-version"]
	if !ok {
		t.Fatal("release.yml has no job that publishes the documentation of the release: its version would appear with the next push to the docs")
	}
	if !strings.Contains(j.If, "!contains(needs.version.outputs.version, '-')") {
		t.Errorf("the job runs when %q: a prerelease has no version of the documentation", j.If)
	}
	if !contains(needsOf(j), "release") {
		t.Errorf("the job waits for %v and not for the release: the documentation would be published for a release that failed", needsOf(j))
	}
	perms, _ := j.Permissions.(map[string]any)
	if len(perms) != 1 || perms["actions"] != "write" {
		t.Errorf("the job has the permissions %v: it needs to start a workflow and nothing else", j.Permissions)
	}
	var runs int
	for _, s := range j.Steps {
		if strings.HasPrefix(s.Uses, "actions/checkout") {
			t.Errorf("%s checks out the repository: it only asks GitHub to run a workflow", s.Name)
		}
		if strings.Contains(s.Run, "${{") {
			t.Errorf("%s puts an expression into a script; values go through env", s.Name)
		}
		if strings.Contains(commands(s.Run), "gh workflow run docs.yml --ref main") {
			runs++
		}
	}
	if runs != 1 {
		t.Errorf("%d steps run the docs workflow on main, want one (the docs of the release are built from main, which is where the site is deployed from)", runs)
	}
	docs := workflows(t)["docs.yml"]
	if _, ok := docs.On["workflow_dispatch"]; !ok {
		t.Error("docs.yml cannot be run by hand or by another workflow (workflow_dispatch)")
	}
}

func TestOnlyARunThatPublishesPlansTheVersions(t *testing.T) {
	d, ok := workflows(t)["docs.yml"]
	if !ok {
		t.Fatal("there is no docs.yml")
	}
	plan, snapshots, build, deploy := d.Jobs["plan"], d.Jobs["snapshots"], d.Jobs["build"], d.Jobs["deploy"]

	var planned bool
	for _, s := range plan.Steps {
		if s.ID != "plan" {
			continue
		}
		planned = true
		if s.Env["PUBLISHING"] != "${{ github.event_name != 'pull_request' && !inputs.gate }}" {
			t.Errorf("the plan publishes when %q: a pull request and the gate of a release publish nothing and have no versions to build", s.Env["PUBLISHING"])
		}
		if !strings.Contains(s.Run, `if [ "$PUBLISHING" = true ]`) || !strings.Contains(s.Run, "go run ./tools/docsversions plan") || !strings.Contains(s.Run, `{"versions":[]`) {
			t.Error("the plan does not fall back to no version when the run does not publish")
		}
	}
	if !planned {
		t.Error("the plan job has no step with the id plan")
	}

	if !strings.Contains(snapshots.If, "needs.plan.outputs.count != '0'") {
		t.Errorf("the versions are built when %q: a matrix with no version fails the run", snapshots.If)
	}
	if !contains(needsOf(snapshots), "plan") {
		t.Error("the builds of the versions do not wait for the plan")
	}
	if got, _ := snapshots.Strategy["fail-fast"].(bool); got {
		t.Error("the builds of the versions stop each other at the first failure: the others would not be kept for the next run")
	}
	matrix, _ := snapshots.Strategy["matrix"].(map[string]any)
	if matrix["version"] != "${{ fromJSON(needs.plan.outputs.versions) }}" {
		t.Errorf("the versions that are built are %v, not the ones that the plan names", matrix["version"])
	}
	var cached, built, uploaded bool
	for _, s := range snapshots.Steps {
		switch {
		case strings.HasPrefix(s.Uses, "actions/cache@"):
			cached = true
			key, _ := s.With["key"].(string)
			for _, part := range []string{"matrix.version.id", "matrix.version.sha", "hashFiles('docs/scripts/build-snapshot.sh')", "needs.plan.outputs.settings"} {
				if !strings.Contains(key, part) {
					t.Errorf("the key of the cache of a version lacks %s: a build could be kept for what it is not", part)
				}
			}
		case strings.Contains(s.Run, "docs/scripts/build-snapshot.sh"):
			built = true
			if !strings.Contains(s.If, "cache-hit != 'true'") {
				t.Errorf("%s builds again what the cache has", s.Name)
			}
			if strings.Contains(s.Run, "${{") {
				t.Errorf("%s puts an expression into a script; values go through env", s.Name)
			}
			if s.Env["ID"] != "${{ matrix.version.id }}" || s.Env["COMMIT"] != "${{ matrix.version.sha }}" {
				t.Errorf("%s builds %v at %v, and not the version of the matrix at its commit", s.Name, s.Env["ID"], s.Env["COMMIT"])
			}
		case strings.HasPrefix(s.Uses, "actions/upload-artifact@"):
			uploaded = true
			if s.With["include-hidden-files"] != true {
				t.Errorf("%s leaves out the files that start with a dot (.well-known)", s.Name)
			}
			if name, _ := s.With["name"].(string); name != "docs-${{ matrix.version.id }}" {
				t.Errorf("the build of a version is kept as %q: the site is put together from docs-v*", name)
			}
		}
	}
	if !cached || !built || !uploaded {
		t.Errorf("a version is not cached (%v), built (%v) and kept for the site (%v)", cached, built, uploaded)
	}

	if !contains(needsOf(build), "plan") || !contains(needsOf(build), "snapshots") {
		t.Errorf("the build of the site waits for %v: it needs the plan and the builds of the versions", needsOf(build))
	}
	for _, part := range []string{"!cancelled()", "needs.plan.result == 'success'", `"skipped"`} {
		if !strings.Contains(build.If, part) {
			t.Errorf("the build of the site runs when %q, which lacks %s: a run with no version has the builds of the versions skipped", build.If, part)
		}
	}
	if !strings.Contains(deploy.If, "github.event_name != 'pull_request' && !inputs.gate") || !contains(needsOf(deploy), "build") {
		t.Errorf("the deployment is %q after %v: it is the build that decides", deploy.If, needsOf(deploy))
	}
}

func TestTheChecksLookAtTheRootAndTheAssembledSiteIsCheckedBeforeItIsUploaded(t *testing.T) {
	d := workflows(t)["docs.yml"]
	build := d.Jobs["build"]
	order := []string{"Build", "Verify generated SEO assets", "Accessibility of every page (axe-core, dark and light theme)", "Lighthouse budgets", "Download the documentation of the releases", "Put the versions together"}
	last := -1
	for _, name := range order {
		i := stepIndex(build, name)
		if i < 0 {
			t.Fatalf("the build has no step %q", name)
		}
		if i < last {
			t.Errorf("the step %q comes before one that has to come first: the checks of the root are made on docs/dist, and what the versions are put together from is not changed by them", name)
		}
		last = i
	}
	build0 := build.Steps[stepIndex(build, "Build")]
	if build0.Env["DOCS_VERSIONS"] != "${{ needs.plan.outputs.publishing == 'true' && '1' || '' }}" {
		t.Errorf("the switcher is asked for with %q: it belongs to the site that is published", build0.Env["DOCS_VERSIONS"])
	}
	together := build.Steps[stepIndex(build, "Put the versions together")]
	if !strings.Contains(together.If, "needs.plan.outputs.publishing == 'true'") {
		t.Errorf("the versions are put together when %q", together.If)
	}
	assemble := strings.Index(together.Run, "docsversions assemble")
	check := strings.Index(together.Run, "docsversions check")
	if assemble < 0 || check < assemble {
		t.Error("the site is not checked after it is put together")
	}
	if strings.Contains(together.Run, "${{") {
		t.Error("the step that puts the site together has an expression in its script; the plan goes through env")
	}
	upload := build.Steps[len(build.Steps)-1]
	if !strings.HasPrefix(upload.Uses, "actions/upload-pages-artifact@") {
		t.Fatalf("the last step of the build is %q, not the upload of the site", upload.Uses)
	}
	if path, _ := upload.With["path"].(string); !strings.Contains(path, "{0}/site', runner.temp") || !strings.Contains(path, "'docs/dist'") {
		t.Errorf("the site that is uploaded is %q: the assembled site when the run publishes, docs/dist when it does not", path)
	}
}
