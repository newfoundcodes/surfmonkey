// Command release prepares, checks and writes the notes of a Surfmonkey release.
//
// CHANGELOG.md is where the notes of a release are written; this program keeps the rest in step with it:
//
//	release check    [-version X.Y.Z]   hold CHANGELOG.md to its layout, to Semantic Versioning and to the browser
//	                                    that internal/bundled/browsers.lock.json pins
//	release prepare  -version X.Y.Z     move [Unreleased] under a new heading, name the embedded browser, fix the links
//	release notes    -version X.Y.Z     write the body of the GitHub release
//	release sync     -version X.Y.Z     give a published release body the changelog's current words
//	release versions                    list the released versions, newest first
//
// The next version comes from git-cliff (see cliff.toml and the release process page of the docs), which also writes
// the list of commits that "notes" appends.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		if !errors.Is(err, errReported) {
			fmt.Fprintln(os.Stderr, "release:", err)
		}
		os.Exit(1)
	}
}

// errReported is returned when the problems have already been printed.
var errReported = errors.New("reported")

const usage = `usage: release <command> [flags]

commands:
  check      hold CHANGELOG.md to its layout and to the browser that the lock file pins
  prepare    turn [Unreleased] into the release of -version
  notes      write the body of the GitHub release of -version
  sync       give a published release body the changelog's current words
  versions   list the released versions, newest first

run "release <command> -h" for the flags of a command`

func run(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "-help" || args[0] == "--help" {
		fmt.Fprintln(stderr, usage)
		if len(args) == 0 {
			return errReported
		}
		return nil
	}
	switch args[0] {
	case "check":
		return runCheck(args[1:], stdout, stderr)
	case "prepare":
		return runPrepare(args[1:], stdout, stderr)
	case "notes":
		return runNotes(args[1:], stdout, stderr)
	case "sync":
		return runSync(args[1:], stdout, stderr)
	case "versions":
		return runVersions(args[1:], stdout, stderr)
	}
	return fmt.Errorf("unknown command %q\n%s", args[0], usage)
}

func newFlags(name string, stderr io.Writer) *flag.FlagSet {
	fs := flag.NewFlagSet("release "+name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	return fs
}

func load(path string) (*changelog, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	c, err := parse(string(data))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

// annotate prints a problem the way GitHub Actions shows it, next to the plain line, when running there.
func annotate(stderr io.Writer, file, msg string) {
	if os.Getenv("GITHUB_ACTIONS") == "true" {
		fmt.Fprintf(stderr, "::error file=%s::%s\n", file, strings.ReplaceAll(msg, "\n", " "))
		return
	}
	fmt.Fprintf(stderr, "%s: %s\n", file, msg)
}

func runCheck(args []string, stdout, stderr io.Writer) error {
	fs := newFlags("check", stderr)
	file := fs.String("changelog", "CHANGELOG.md", "the changelog")
	lock := fs.String("lock", "internal/bundled/browsers.lock.json", "the lock file that pins the embedded browser; empty to skip")
	version := fs.String("version", "", "the version about to be tagged: its section has to be the newest")
	if err := fs.Parse(args); err != nil {
		return err
	}
	c, err := load(*file)
	if err != nil {
		return err
	}
	browser := ""
	if *lock != "" {
		if browser, err = readLock(*lock); err != nil {
			return err
		}
	}
	problems := c.check(checkOptions{Version: strings.TrimPrefix(*version, "v"), Browser: browser})
	for _, p := range problems {
		annotate(stderr, *file, p)
	}
	if len(problems) > 0 {
		fmt.Fprintf(stderr, "%d problem(s) in %s\n", len(problems), *file)
		return errReported
	}
	fmt.Fprintf(stdout, "%s is in order: %d section(s), %d released\n", *file, len(c.Sections), len(c.released()))
	return nil
}

func runPrepare(args []string, stdout, stderr io.Writer) error {
	fs := newFlags("prepare", stderr)
	file := fs.String("changelog", "CHANGELOG.md", "the changelog")
	lock := fs.String("lock", "internal/bundled/browsers.lock.json", "the lock file that pins the embedded browser")
	version := fs.String("version", "", "the version to release, like 0.2.0 (required)")
	date := fs.String("date", time.Now().UTC().Format("2006-01-02"), "the date of the release, YYYY-MM-DD")
	repo := fs.String("repo", "", "the repository address, https://github.com/owner/name (default: read from the changelog)")
	dry := fs.Bool("dry-run", false, "print the new section instead of writing the file")
	if err := fs.Parse(args); err != nil {
		return err
	}
	v := strings.TrimPrefix(*version, "v")
	if v == "" {
		return errors.New("-version is required")
	}
	c, err := load(*file)
	if err != nil {
		return err
	}
	browser, err := readLock(*lock)
	if err != nil {
		return err
	}
	if err := c.prepare(v, *date, browser, *repo); err != nil {
		return err
	}
	if *dry {
		s, _, _ := c.find(v)
		fmt.Fprintf(stdout, "## [%s] - %s\n\n%s\n", s.Version, s.Date, s.Body)
		return nil
	}
	if err := os.WriteFile(*file, []byte(c.render()), 0o644); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "%s: [Unreleased] is now [%s] - %s, embedding %s\n", *file, v, *date, browser)
	return nil
}

func runNotes(args []string, stdout, stderr io.Writer) error {
	fs := newFlags("notes", stderr)
	file := fs.String("changelog", "CHANGELOG.md", "the changelog")
	lock := fs.String("lock", "internal/bundled/browsers.lock.json", "the lock file that pins the embedded browser")
	version := fs.String("version", "", "the version whose notes to write (required)")
	hashes := fs.String("hashes", "", "file with the Markdown table of the browser archives' hashes (required)")
	commits := fs.String("commits", "", "file with the Markdown list of the release's commits (git-cliff), optional")
	repo := fs.String("repo", os.Getenv("GITHUB_REPOSITORY"), "owner/name of the repository")
	out := fs.String("out", "", "file to write; standard output when empty")
	if err := fs.Parse(args); err != nil {
		return err
	}
	v := strings.TrimPrefix(*version, "v")
	if v == "" {
		return errors.New("-version is required")
	}
	if *hashes == "" {
		return errors.New("-hashes is required")
	}
	c, err := load(*file)
	if err != nil {
		return err
	}
	browser, err := readLock(*lock)
	if err != nil {
		return err
	}
	h, err := os.ReadFile(*hashes)
	if err != nil {
		return err
	}
	var cm []byte
	if *commits != "" {
		if cm, err = os.ReadFile(*commits); err != nil {
			return err
		}
	}
	text, err := c.notes(notesOptions{Version: v, Browser: browser, Hashes: string(h), Commits: string(cm), Repo: *repo})
	if err != nil {
		annotate(stderr, *file, err.Error())
		return errReported
	}
	if *out == "" {
		_, err = io.WriteString(stdout, text)
		return err
	}
	return os.WriteFile(*out, []byte(text), 0o644)
}

func runVersions(args []string, stdout, stderr io.Writer) error {
	fs := newFlags("versions", stderr)
	file := fs.String("changelog", "CHANGELOG.md", "the changelog")
	stable := fs.Bool("stable", false, "leave out pre-releases")
	limit := fs.Int("n", 0, "at most this many (0 for all)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	c, err := load(*file)
	if err != nil {
		return err
	}
	n := 0
	for _, s := range c.released() {
		if *stable {
			if v, err := parseSemver(s.Version); err != nil || len(v.Pre) > 0 {
				continue
			}
		}
		fmt.Fprintln(stdout, s.Version)
		n++
		if *limit > 0 && n >= *limit {
			break
		}
	}
	return nil
}

func runSync(args []string, stdout, stderr io.Writer) error {
	fs := newFlags("sync", stderr)
	file := fs.String("changelog", "CHANGELOG.md", "the changelog")
	version := fs.String("version", "", "the version whose published notes to bring up to date (required)")
	body := fs.String("body", "", "file with the body of the published release (required)")
	out := fs.String("out", "", "file to write; standard output when empty")
	if err := fs.Parse(args); err != nil {
		return err
	}
	v := strings.TrimPrefix(*version, "v")
	if v == "" || *body == "" {
		return errors.New("-version and -body are required")
	}
	c, err := load(*file)
	if err != nil {
		return err
	}
	published, err := os.ReadFile(*body)
	if err != nil {
		return err
	}
	text, err := c.resync(v, string(published))
	if err != nil {
		return err
	}
	if *out == "" {
		_, err = io.WriteString(stdout, text)
		return err
	}
	return os.WriteFile(*out, []byte(text), 0o644)
}
