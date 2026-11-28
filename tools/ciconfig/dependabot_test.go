package ciconfig_test

import (
	"fmt"
	"os/exec"
	"path"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// dependabotFile is the part of .github/dependabot.yml that these tests read.
type dependabotFile struct {
	Version int      `yaml:"version"`
	Updates []update `yaml:"updates"`
}

type update struct {
	Ecosystem   string   `yaml:"package-ecosystem"`
	Directory   string   `yaml:"directory"`
	Directories []string `yaml:"directories"`
	Schedule    struct {
		Interval string `yaml:"interval"`
		Day      string `yaml:"day"`
	} `yaml:"schedule"`
	Cooldown struct {
		Default int `yaml:"default-days"`
		Major   int `yaml:"semver-major-days"`
	} `yaml:"cooldown"`
	Groups map[string]struct {
		Patterns    []string `yaml:"patterns"`
		UpdateTypes []string `yaml:"update-types"`
	} `yaml:"groups"`
	CommitMessage struct {
		Prefix  string `yaml:"prefix"`
		Include string `yaml:"include"`
	} `yaml:"commit-message"`
}

// dirs are the directories that an entry looks at, as it wrote them (directory, or directories with their globs).
func (u update) dirs() []string {
	if u.Directory != "" {
		return []string{u.Directory}
	}
	return u.Directories
}

func readDependabot(t *testing.T) dependabotFile {
	t.Helper()
	var d dependabotFile
	if err := yaml.Unmarshal([]byte(readFile(t, ".github/dependabot.yml")), &d); err != nil {
		t.Fatal(err)
	}
	if d.Version != 2 || len(d.Updates) == 0 {
		t.Fatalf("dependabot.yml is version %d with %d entries", d.Version, len(d.Updates))
	}
	return d
}

// tracked lists the files that git tracks: what Dependabot sees, and none of what a checkout has built or downloaded.
func tracked(t *testing.T) []string {
	t.Helper()
	out, err := exec.Command("git", "-C", repo(t), "-c", "core.quotepath=false", "ls-files", "-z").Output()
	if err != nil {
		t.Skipf("the files of the repository cannot be listed (%v): this needs git and a repository", err)
	}
	var files []string
	for _, f := range strings.Split(string(out), "\x00") {
		if f != "" {
			files = append(files, f)
		}
	}
	return files
}

// manifest is a file that a package manager reads, with the ecosystem that Dependabot names it by and the directory (from the
// root of the repository) that an entry has to give for it.
type manifest struct{ ecosystem, dir, file string }

func rootedDir(file string) string {
	if d := path.Dir(file); d != "." {
		return "/" + d
	}
	return "/"
}

func classify(file string) (manifest, bool) {
	base := path.Base(file)
	m := manifest{dir: rootedDir(file), file: file}
	switch {
	case base == "go.mod":
		m.ecosystem = "gomod"
	case base == "package.json":
		m.ecosystem = "npm"
	case base == "Dockerfile" || strings.HasPrefix(base, "Dockerfile.") || strings.HasSuffix(base, ".dockerfile"):
		m.ecosystem = "docker"
	case strings.HasSuffix(base, ".tf"):
		m.ecosystem = "terraform"
	case base == ".devcontainer.json" || base == "devcontainer.json" && strings.Contains(file, ".devcontainer/"):
		m.ecosystem, m.dir = "devcontainers", "/"
	case strings.HasPrefix(file, ".github/workflows/") && (strings.HasSuffix(base, ".yml") || strings.HasSuffix(base, ".yaml")):
		m.ecosystem, m.dir = "github-actions", "/"
	case base == "action.yml" || base == "action.yaml":
		m.ecosystem = "github-actions"
	case (strings.HasPrefix(base, "docker-compose") || strings.HasPrefix(base, "compose.")) && (strings.HasSuffix(base, ".yml") || strings.HasSuffix(base, ".yaml")):
		m.ecosystem = "docker-compose"
	case base == "Chart.yaml":
		m.ecosystem = "helm"
	case base == ".pre-commit-config.yaml":
		m.ecosystem = "pre-commit"
	case base == "flake.nix":
		m.ecosystem = "nix"
	default:
		return manifest{}, false
	}
	return m, true
}

// nothingToUpdate are the manifests that have no entry, because there is nothing in them for Dependabot to update. The reason is
// checked, so that the exception ends on the day that it stops being true.
var nothingToUpdate = map[string]func(t *testing.T, file string, files []string) error{
	"docker-compose": func(t *testing.T, file string, _ []string) error {
		for _, line := range strings.Split(readFile(t, file), "\n") {
			if v, ok := strings.CutPrefix(strings.TrimSpace(line), "image:"); ok {
				if v = strings.TrimSpace(v); !strings.HasPrefix(v, "ghcr.io/newfoundcodes/surfmonkey:") {
					return fmt.Errorf("it names the image %s, which is not one of this project's own", v)
				}
			}
		}
		return nil
	},
	"helm": func(t *testing.T, file string, _ []string) error {
		if regexp.MustCompile(`(?m)^dependencies:`).MatchString(readFile(t, file)) {
			return fmt.Errorf("the chart has dependencies")
		}
		return nil
	},
	"pre-commit": func(t *testing.T, file string, _ []string) error {
		if regexp.MustCompile(`(?m)^\s*-?\s*rev:`).MatchString(readFile(t, file)) {
			return fmt.Errorf("it pins a hook repository with rev")
		}
		return nil
	},
	"nix": func(_ *testing.T, file string, files []string) error {
		lock := path.Join(path.Dir(file), "flake.lock")
		for _, f := range files {
			if f == lock {
				return fmt.Errorf("%s is tracked, and pins the inputs", lock)
			}
		}
		return nil
	},
}

func (u update) covers(m manifest) bool {
	if u.Ecosystem != m.ecosystem {
		return false
	}
	for _, d := range u.dirs() {
		if ok, _ := path.Match(d, m.dir); ok {
			return true
		}
	}
	return false
}

func TestDependabotHasAnEntryForEveryManifest(t *testing.T) {
	d := readDependabot(t)
	files := tracked(t)
	seen := map[string]bool{}
	for _, f := range files {
		m, ok := classify(f)
		if !ok {
			continue
		}
		seen[m.ecosystem] = true
		if check, exempt := nothingToUpdate[m.ecosystem]; exempt {
			if err := check(t, f, files); err != nil {
				t.Errorf("%s has no entry in dependabot.yml, which was right while it had nothing to update, and now: %v", f, err)
			}
			continue
		}
		covered := false
		for _, u := range d.Updates {
			covered = covered || u.covers(m)
		}
		if !covered {
			t.Errorf("%s is read by %s and no entry of dependabot.yml gives it the directory %s", f, m.ecosystem, m.dir)
		}
	}
	for _, eco := range []string{"gomod", "npm", "docker", "terraform", "devcontainers", "github-actions"} {
		if !seen[eco] {
			t.Errorf("no %s manifest was found: the inventory of this test is wrong", eco)
		}
	}
}

func TestEveryDependabotEntryHasSomethingToUpdate(t *testing.T) {
	d := readDependabot(t)
	var found []manifest
	for _, f := range tracked(t) {
		if m, ok := classify(f); ok {
			found = append(found, m)
		}
	}
	for _, u := range d.Updates {
		if len(u.dirs()) == 0 {
			t.Errorf("an entry for %s has no directory", u.Ecosystem)
		}
		for _, dir := range u.dirs() {
			if !strings.HasPrefix(dir, "/") {
				t.Errorf("%s: the directory %q does not start at the root of the repository", u.Ecosystem, dir)
			}
			hit := false
			for _, m := range found {
				if m.ecosystem == u.Ecosystem {
					if ok, _ := path.Match(dir, m.dir); ok {
						hit = true
					}
				}
			}
			if !hit {
				t.Errorf("%s looks in %s, where no manifest of it is tracked", u.Ecosystem, dir)
			}
		}
	}
}

// commitTypes are the types that the commit-msg hook accepts, read from the hook so that they cannot drift.
func commitTypes(t *testing.T) map[string]bool {
	t.Helper()
	m := regexp.MustCompile(`subject_pattern='\^\(([a-z|]+)\)`).FindStringSubmatch(readFile(t, "scripts/hooks/hooks.sh"))
	if m == nil {
		t.Fatal("the commit types of scripts/hooks/hooks.sh were not found")
	}
	types := map[string]bool{}
	for _, ty := range strings.Split(m[1], "|") {
		types[ty] = true
	}
	return types
}

// A patch or minor update of everything that an entry looks after comes as one pull request of its kind a week; a major update is
// not in a group, because a group takes every update type that it does not name, and gets a pull request of its own.
func TestDependabotKeepsMajorUpdatesApart(t *testing.T) {
	d := readDependabot(t)
	for _, u := range d.Updates {
		name := u.Ecosystem + " " + strings.Join(u.dirs(), ",")
		kinds := map[string]bool{}
		for g, grp := range u.Groups {
			if len(grp.UpdateTypes) != 1 {
				t.Errorf("%s: the group %s has the update types %v: each group takes exactly one of patch and minor, so that a pull request of patch updates is only that", name, g, grp.UpdateTypes)
				continue
			}
			ty := grp.UpdateTypes[0]
			if ty != "patch" && ty != "minor" {
				t.Errorf("%s: the group %s takes %q updates: only patch and minor ones are grouped", name, g, ty)
			}
			if !strings.HasSuffix(g, "-"+ty) {
				t.Errorf("%s: the group %s takes %s updates, and its name does not say so", name, g, ty)
			}
			if len(grp.Patterns) == 0 {
				t.Errorf("%s: the group %s has no patterns", name, g)
			}
			kinds[ty] = true
		}
		if !kinds["patch"] || !kinds["minor"] {
			t.Errorf("%s: it has groups for %v, and needs one for patch and one for minor updates", name, sortedKeys(kinds))
		}
	}
}

func TestDependabotEntriesAreSetUpTheSameWay(t *testing.T) {
	d := readDependabot(t)
	types := commitTypes(t)
	for _, u := range d.Updates {
		name := u.Ecosystem + " " + strings.Join(u.dirs(), ",")
		if u.Schedule.Interval != "weekly" || u.Schedule.Day != "monday" {
			t.Errorf("%s: it is checked %s on %q, and every entry is checked weekly on Monday, so that one review day takes the whole week", name, u.Schedule.Interval, u.Schedule.Day)
		}
		if u.Cooldown.Default < 3 || u.Cooldown.Major < u.Cooldown.Default {
			t.Errorf("%s: the cooldown is %+v: a release is proposed after three days at the least, and a major one later still", name, u.Cooldown)
		}
		if !types[u.CommitMessage.Prefix] {
			t.Errorf("%s: the commit prefix %q is not a type that the commit-msg hook accepts", name, u.CommitMessage.Prefix)
		}
		if u.CommitMessage.Include != "scope" {
			t.Errorf("%s: the commit message does not include the scope, so it would read %s: bump... and not %s(deps): bump...", name, u.CommitMessage.Prefix, u.CommitMessage.Prefix)
		}
	}
}
