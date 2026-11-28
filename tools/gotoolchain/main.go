// Command gotoolchain keeps the Go toolchain that the module builds with in step with the releases of Go.
//
//	gotoolchain check [-mod go.mod] [-releases URL|FILE] [-json] [-output FILE]   what the module builds with, and what is newer
//	gotoolchain bump  [-mod go.mod] [-releases URL|FILE]                          write the newest release of the series into go.mod
//
// go.mod says the least Go that the module needs (the go line) and, optionally, the Go that it is built with (the toolchain
// line): the go command, setup-go and the Docker builds that follow go.mod use that one. Without the line the module is built
// with the first release of its series, and the fixes of the later ones (the standard library's most of all, which is what
// govulncheck reports on) are not in the build. .github/workflows/go-toolchain.yml runs bump every week and opens a pull
// request when a release of the series is out that the module does not build with yet; a series newer than the module's is
// only reported, because moving the least Go that a module needs is a decision.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"
)

// defaultReleases is the list that go.dev/dl serves as JSON: the newest release of each series that Go supports (the two newest
// series), newest first. The list with every release, release candidates and the series that are no longer supported
// included, is the same address with &include=all.
const defaultReleases = "https://go.dev/dl/?mode=json"

// maxListBytes caps what is read of a list of releases (the real one is well under a megabyte).
const maxListBytes = 8 << 20

// deps are the parts of the world that the commands use, so that the tests can replace them.
type deps struct {
	// fetch returns the list of releases that an https address or a file holds.
	fetch func(source string) ([]byte, error)
	// write replaces the contents of a file that exists.
	write func(path string, data []byte) error
}

func realDeps() deps {
	return deps{
		fetch: fetcher(&http.Client{Timeout: 30 * time.Second}),
		write: func(path string, data []byte) error { return os.WriteFile(path, data, 0o644) },
	}
}

// fetcher reads a list from an https address with client, or from the file that a name that is not an address says.
func fetcher(client *http.Client) func(source string) ([]byte, error) {
	return func(source string) ([]byte, error) { return fetch(client, source) }
}

func fetch(client *http.Client, source string) ([]byte, error) {
	if strings.HasPrefix(source, "http://") {
		return nil, fmt.Errorf("%s: the list is read over https", source)
	}
	if !strings.HasPrefix(source, "https://") {
		return os.ReadFile(source)
	}
	resp, err := client.Get(source)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s answered %s", source, resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxListBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxListBytes {
		return nil, fmt.Errorf("%s is more than %d bytes", source, maxListBytes)
	}
	return data, nil
}

func main() {
	os.Exit(run(os.Args[1:], realDeps(), os.Stdout, os.Stderr))
}

func run(args []string, d deps, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		usage(stderr)
		return 2
	}
	var err error
	switch args[0] {
	case "check":
		err = cmdCheck(args[1:], d, stdout, stderr)
	case "bump":
		err = cmdBump(args[1:], d, stdout, stderr)
	case "help", "-h", "--help":
		usage(stderr)
		return 0
	default:
		usage(stderr)
		err = fmt.Errorf("unknown command %q", args[0])
	}
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "gotoolchain:", err)
		return 1
	}
	return 0
}

func usage(w io.Writer) {
	_, _ = fmt.Fprint(w, `usage: go run ./tools/gotoolchain <command> [flags]

commands:
  check  say which Go the module builds with, the newest release of its series and whether there is a newer series
  bump   write the newest release of the series into the toolchain line of go.mod

run a command with -h for its flags
`)
}

// ---------------------------------------------------------------------------

type commonFlags struct {
	mod      *string
	releases *string
}

func addCommon(fs *flag.FlagSet) commonFlags {
	return commonFlags{
		mod:      fs.String("mod", "go.mod", "the go.mod to read"),
		releases: fs.String("releases", defaultReleases, "the list of releases of Go: an https address, or a file (the JSON of go.dev/dl/?mode=json)"),
	}
}

// load reads go.mod and the list, and works out where the module stands.
func load(c commonFlags, d deps) (state, string, error) {
	mod, err := os.ReadFile(*c.mod)
	if err != nil {
		return state{}, "", err
	}
	data, err := d.fetch(*c.releases)
	if err != nil {
		return state{}, "", fmt.Errorf("the list of releases: %w", err)
	}
	releases, err := parseReleases(data)
	if err != nil {
		return state{}, "", fmt.Errorf("the list of releases: %w", err)
	}
	st, err := analyze(string(mod), releases)
	return st, string(mod), err
}

// versionText is what may be written into a file or an output: a Go version and nothing else.
var versionText = regexp.MustCompile(`^go[0-9]+\.[0-9]+(?:\.[0-9]+)?(?:(?:rc|beta)[0-9]+)?$`)

func cmdCheck(args []string, d deps, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	fs.SetOutput(stderr)
	c := addCommon(fs)
	asJSON := fs.Bool("json", false, "print the state as JSON")
	output := fs.String("output", "", "append the state to this file as name=value lines (the file of $GITHUB_OUTPUT)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	st, _, err := load(c, d)
	if err != nil {
		return err
	}
	if *output != "" {
		if err := appendOutput(*output, st); err != nil {
			return err
		}
	}
	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(st)
	}
	_, err = fmt.Fprint(stdout, st.describe())
	return err
}

// appendOutput appends the state to path the way a workflow reads the outputs of a step: a name=value line each. A value that is
// not a Go version, a number, a boolean or empty is refused before anything is written, because a line of it could start a line of
// another name (the file is $GITHUB_OUTPUT).
func appendOutput(path string, st state) error {
	var b strings.Builder
	for _, kv := range [][2]string{
		{"current", st.Current}, {"latest", st.Latest}, {"series", st.Series}, {"newest", st.Newest},
		{"behind", fmt.Sprint(st.Behind)}, {"new-series", st.NewSeries}, {"unsupported", fmt.Sprint(st.Unsupported)},
	} {
		if v := kv[1]; v != "" && v != "true" && v != "false" && !versionText.MatchString(v) {
			return fmt.Errorf("%s is %q, which is not a Go version", kv[0], v)
		}
		fmt.Fprintf(&b, "%s=%s\n", kv[0], kv[1])
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(b.String()); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func cmdBump(args []string, d deps, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("bump", flag.ContinueOnError)
	fs.SetOutput(stderr)
	c := addCommon(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	st, mod, err := load(c, d)
	if err != nil {
		return err
	}
	if st.Unsupported {
		return fmt.Errorf("no stable release of %s is listed: the series is no longer supported, and moving to a newer one is for a person to do", st.Series)
	}
	if !st.Behind {
		_, err = fmt.Fprintf(stdout, "%s builds with %s, the newest release of %s: nothing to do\n", *c.mod, st.Current, st.Series)
		return err
	}
	out, err := setToolchain(mod, st.Latest)
	if err != nil {
		return err
	}
	if err := d.write(*c.mod, []byte(out)); err != nil {
		return err
	}
	_, err = fmt.Fprintf(stdout, "%s: toolchain %s -> %s\n", *c.mod, st.Current, st.Latest)
	return err
}
