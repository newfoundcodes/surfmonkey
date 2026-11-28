// Command repro checks that the binaries of Surfmonkey are reproducible: one commit, built twice, is the same bytes.
//
//	repro check   [-repo .] [-targets LIST] [-bundled] [-version V] [-settle 2s] [-keep DIR] [-summary FILE]
//	repro build   -out DIR [-repo .] [-targets LIST] [-bundled] [-version V]
//	repro compare [-summary FILE] REPORT REPORT...
//
// check clones the commit that the repository is at twice, into two folders that differ in name and depth, and builds it in each
// with scripts/build.sh: with a build cache of its own, with another time zone and locale, and a pause between the two, which is
// what could put the folder, the clock or the machine into the file. The hash of every binary has to be the same in both.
//
// build builds in the checkout it is given and writes the hash of every binary to DIR/report.json, and compare says whether the
// reports of builds made elsewhere (another machine, another operating system) are the same: the same commit built on a Linux, a
// macOS and a Windows runner is the same bytes. Reports of builds of different commits, versions, Go releases or flavours are
// refused, since they are not meant to be the same.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"
)

// defaultScript is the script that makes every binary of a release.
const defaultScript = "scripts/build.sh"

// defaultTargets are the six platforms that a release has installers for.
var defaultTargets = []string{"linux/amd64", "linux/arm64", "darwin/amd64", "darwin/arm64", "windows/amd64", "windows/arm64"}

// deps are the parts of the world that the commands use, so that the tests can replace them.
type deps struct {
	// output runs a short command in dir with env as its whole environment and returns what it printed on stdout, trimmed.
	output func(dir string, env []string, name string, args ...string) (string, error)
	// stream runs a long command and shows what it prints on w.
	stream func(w io.Writer, dir string, env []string, name string, args ...string) error
	// sleep waits.
	sleep func(time.Duration)
	// environ is the environment of this process.
	environ func() []string
	// mkdirTemp makes a folder of its own in the temporary folder.
	mkdirTemp func() (string, error)
}

func realDeps() deps {
	return deps{
		output: func(dir string, env []string, name string, args ...string) (string, error) {
			cmd := exec.Command(name, args...)
			cmd.Dir, cmd.Env = dir, env
			var stderr strings.Builder
			cmd.Stderr = &stderr
			out, err := cmd.Output()
			if err != nil {
				return "", fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
			}
			return strings.TrimSpace(string(out)), nil
		},
		stream: func(w io.Writer, dir string, env []string, name string, args ...string) error {
			cmd := exec.Command(name, args...)
			cmd.Dir, cmd.Env, cmd.Stdout, cmd.Stderr = dir, env, w, w
			if err := cmd.Run(); err != nil {
				return fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
			}
			return nil
		},
		sleep:     time.Sleep,
		environ:   os.Environ,
		mkdirTemp: func() (string, error) { return os.MkdirTemp("", "repro-") },
	}
}

// app is a run of the tool.
type app struct {
	d              deps
	stdout, stderr io.Writer
}

func main() {
	a := &app{d: realDeps(), stdout: os.Stdout, stderr: os.Stderr}
	os.Exit(a.run(os.Args[1:]))
}

func (a *app) run(args []string) int {
	if len(args) == 0 {
		a.usage()
		return 2
	}
	var err error
	switch args[0] {
	case "check":
		err = a.cmdCheck(args[1:])
	case "build":
		err = a.cmdBuild(args[1:])
	case "compare":
		err = a.cmdCompare(args[1:])
	case "help", "-h", "--help":
		a.usage()
		return 0
	default:
		a.usage()
		err = fmt.Errorf("unknown command %q", args[0])
	}
	switch {
	case errors.Is(err, flag.ErrHelp):
		return 0
	case errors.Is(err, errDiffer):
		// The table and the reasons have been printed.
		return 1
	case err != nil:
		_, _ = fmt.Fprintln(a.stderr, "repro:", err)
		return 1
	}
	return 0
}

func (a *app) usage() {
	_, _ = fmt.Fprint(a.stderr, `usage: go run ./tools/repro <command> [flags]

commands:
  check    build the commit twice, from two clones in different folders, and compare the hashes
  build    build in the checkout and write the hash of every binary to DIR/report.json
  compare  say whether the reports of builds made elsewhere are the same

run a command with -h for its flags
`)
}

// errDiffer says that builds that should be the same are not. The comparison has been printed, so that nothing more is.
var errDiffer = errors.New("the builds differ")

// ---------------------------------------------------------------------------

type buildFlags struct {
	repo    *string
	script  *string
	targets *string
	bundled *bool
	version *string
}

func addBuildFlags(fs *flag.FlagSet) buildFlags {
	return buildFlags{
		repo:    fs.String("repo", ".", "the checkout to build"),
		script:  fs.String("script", defaultScript, "the build script, relative to the checkout"),
		targets: fs.String("targets", strings.Join(defaultTargets, ","), "the platforms to build, as os/arch separated by commas"),
		bundled: fs.Bool("bundled", false, "embed the browser (downloads it, or takes it from the cache); the default builds the slim binary, which is all of the code but the archive"),
		version: fs.String("version", "", "the version to stamp (default 0.0.0-repro+ and the commit): the same for every build that is compared"),
	}
}

func (b buildFlags) options() (buildOpts, error) {
	targets, err := parseTargets(*b.targets)
	if err != nil {
		return buildOpts{}, err
	}
	if *b.version != "" && !versionRE.MatchString(*b.version) {
		return buildOpts{}, fmt.Errorf("the version %q is not made of letters, digits and . _ + -", *b.version)
	}
	return buildOpts{repo: *b.repo, script: *b.script, targets: targets, bundled: *b.bundled, version: *b.version}, nil
}

func (a *app) cmdCheck(args []string) error {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	fs.SetOutput(a.stderr)
	bf := addBuildFlags(fs)
	settle := fs.Duration("settle", 2*time.Second, "how long to wait between the two builds, so that a clock that got into the binary shows")
	keep := fs.String("keep", "", "build in this folder and keep the clones, the binaries and the reports there (when the builds differ they are kept in a folder of the temporary folder anyway)")
	summary := fs.String("summary", "", "append the result as a Markdown table to this file ($GITHUB_STEP_SUMMARY)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("check takes no arguments, got %q", fs.Args())
	}
	o, err := bf.options()
	if err != nil {
		return err
	}
	return a.check(checkOpts{buildOpts: o, settle: *settle, keep: *keep, summary: *summary})
}

func (a *app) cmdBuild(args []string) error {
	fs := flag.NewFlagSet("build", flag.ContinueOnError)
	fs.SetOutput(a.stderr)
	bf := addBuildFlags(fs)
	out := fs.String("out", "", "the folder to write report.json to (required)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("build takes no arguments, got %q", fs.Args())
	}
	if *out == "" {
		return errors.New("build needs -out DIR")
	}
	o, err := bf.options()
	if err != nil {
		return err
	}
	o.env = a.d.environ()
	rep, err := a.build(o)
	if err != nil {
		return err
	}
	if err := writeReport(*out, rep); err != nil {
		return err
	}
	_, err = fmt.Fprint(a.stdout, rep.text())
	return err
}

func (a *app) cmdCompare(args []string) error {
	fs := flag.NewFlagSet("compare", flag.ContinueOnError)
	fs.SetOutput(a.stderr)
	summary := fs.String("summary", "", "append the result as a Markdown table to this file ($GITHUB_STEP_SUMMARY)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() < 2 {
		return errors.New("compare needs two reports or more")
	}
	var inputs []input
	for _, path := range fs.Args() {
		rep, err := readReport(path)
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		inputs = append(inputs, input{name: path, report: rep})
	}
	cmp, err := compare(inputs)
	if err != nil {
		return err
	}
	return a.conclude(cmp, *summary)
}

// conclude prints the comparison, appends it to the summary when there is one, and says whether it is a pass.
func (a *app) conclude(cmp comparison, summary string) error {
	if _, err := fmt.Fprint(a.stdout, cmp.text()); err != nil {
		return err
	}
	if summary != "" {
		if err := appendFile(summary, cmp.markdown()); err != nil {
			return err
		}
	}
	if !cmp.identical() {
		return errDiffer
	}
	return nil
}

func appendFile(path, text string) error {
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(text); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}
