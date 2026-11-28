package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// checkOpts say what to check.
type checkOpts struct {
	buildOpts
	settle  time.Duration // the pause between the builds
	keep    string        // keep everything here
	summary string
}

// variant is one of the two builds: where it happens and what is different around it.
type variant struct {
	name string
	path string // of the clone, from the folder of the check
	tz   string
	lang string
}

// The two builds differ in everything that is not meant to matter: the name and the depth of the folder (a path that gets into a
// binary shows), the build cache (nothing compiled by the other is reused), the temporary folder, the time zone (a local time
// shows, and the second zone is half a day and more away from the first), the locale, and the time at which they run.
var variants = [2]variant{
	{name: "a", path: filepath.Join("a", "surfmonkey"), tz: "UTC", lang: "C"},
	{name: "b", path: filepath.Join("b", "another", "place", "for-the-second-checkout"), tz: "Pacific/Kiritimati", lang: "C.UTF-8"},
}

func (a *app) check(o checkOpts) error {
	repo, err := filepath.Abs(o.repo)
	if err != nil {
		return err
	}
	base := a.d.environ()
	commit, err := a.d.output(repo, base, "git", "rev-parse", "HEAD")
	if err != nil {
		return fmt.Errorf("the commit of %s: %w", repo, err)
	}
	if dirty, err := a.d.output(repo, base, "git", "status", "--porcelain"); err == nil && dirty != "" {
		_, _ = fmt.Fprintln(a.stderr, "repro: the checkout has changes that are not committed; what is built is the commit")
	}

	root := o.keep
	if root == "" {
		if root, err = a.d.mkdirTemp(); err != nil {
			return err
		}
	} else if err := os.MkdirAll(root, 0o755); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(a.stderr, "repro: building %d platforms twice from commit %.12s in %s\n", len(o.targets), commit, root)

	var inputs []input
	var dirs []string
	for i, v := range variants {
		dir := filepath.Join(root, v.path)
		rep, err := a.buildVariant(o, v, repo, commit, root, dir, base)
		if err != nil {
			return fmt.Errorf("build %s: %w", v.name, err)
		}
		inputs = append(inputs, input{name: dir, report: rep})
		dirs = append(dirs, dir)
		if i == 0 {
			a.d.sleep(o.settle)
		}
	}
	cmp, err := compare(inputs)
	if err != nil {
		return err
	}
	if err := a.conclude(cmp, o.summary); err != nil {
		if errors.Is(err, errDiffer) {
			a.explainAll(cmp, dirs, base)
			_, _ = fmt.Fprintf(a.stderr, "repro: the builds are kept in %s\n", root)
		}
		return err
	}
	if o.keep == "" {
		return os.RemoveAll(root)
	}
	for i, in := range inputs {
		if err := writeReport(filepath.Join(root, variants[i].name), in.report); err != nil {
			return err
		}
	}
	return nil
}

// buildVariant clones the commit into dir and builds it there as the variant says.
func (a *app) buildVariant(o checkOpts, v variant, repo, commit, root, dir string, base []string) (Report, error) {
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return Report{}, err
	}
	cache := filepath.Join(root, v.name+"-gocache")
	tmp := filepath.Join(root, v.name+"-tmp")
	if err := os.MkdirAll(tmp, 0o755); err != nil {
		return Report{}, err
	}
	// What is big and of no use afterwards goes as soon as the build is done: a cold build cache is hundreds of megabytes.
	defer func() { _ = os.RemoveAll(cache); _ = os.RemoveAll(tmp) }()

	env := withEnv(base, "TZ="+v.tz, "LC_ALL="+v.lang, "GOCACHE="+cache, "TMPDIR="+tmp, "TMP="+tmp, "TEMP="+tmp)
	if _, err := a.d.output(filepath.Dir(dir), env, "git", "clone", "--quiet", "--no-hardlinks", "--", repo, dir); err != nil {
		return Report{}, err
	}
	if _, err := a.d.output(dir, env, "git", "checkout", "--quiet", "--detach", commit); err != nil {
		return Report{}, err
	}
	b := o.buildOpts
	b.repo, b.env = dir, env
	return a.build(b)
}

// explainAll says, for every platform whose binaries differ, how.
func (a *app) explainAll(cmp comparison, dirs []string, env []string) {
	for _, target := range cmp.differing() {
		_, _ = fmt.Fprintf(a.stderr, "\n%s\n", a.explain(target, dirs, env))
	}
}
