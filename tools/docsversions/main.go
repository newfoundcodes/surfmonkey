// Command docsversions decides which versions of the documentation are published, puts the site together from their builds and
// checks the result.
//
//	docsversions plan     [-dir DIR] [-tags FILE] [-min-major N] [-max N]
//	docsversions assemble -root DIR -plan FILE -snapshots DIR -out DIR [-site-url URL] [-base PATH]
//	docsversions check    -site DIR
//
// The root of the site is the documentation of the main branch (the development documentation). Each stable release tag of a
// major version from 1 on has its documentation built from that tag and served under /v1/, /v2/, …; /latest/ goes to the newest of
// them, and versions.json, in the root, lists them for the version switcher in the header of every page. Until there is a release
// there is only the root, versions.json lists that alone, and the switcher shows nothing. .github/workflows/docs.yml runs the
// three in that order; docs/src/content/docs/project/versions.md says what a reader and a maintainer see.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
)

func main() { os.Exit(run(context.Background(), os.Args[1:], os.Stdin, os.Stdout, os.Stderr)) }

func run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		usage(stderr)
		return 2
	}
	var err error
	switch args[0] {
	case "plan":
		err = cmdPlan(ctx, args[1:], stdin, stdout, stderr)
	case "assemble":
		err = cmdAssemble(args[1:], stdout, stderr)
	case "check":
		err = cmdCheck(args[1:], stdout, stderr)
	case "help", "-h", "-help", "--help":
		usage(stdout)
		return 0
	default:
		fmt.Fprintf(stderr, "docsversions: unknown command %q\n", args[0])
		usage(stderr)
		return 2
	}
	switch {
	case err == nil, errors.Is(err, flag.ErrHelp):
		return 0
	default:
		fmt.Fprintf(stderr, "docsversions: %v\n", err)
		return 1
	}
}

func usage(w io.Writer) {
	fmt.Fprint(w, `usage:
  docsversions plan     [-dir DIR] [-tags FILE] [-min-major N] [-max N]
  docsversions assemble -root DIR -plan FILE -snapshots DIR -out DIR [-site-url URL] [-base PATH]
  docsversions check    -site DIR

plan      writes, as JSON, the versions to publish: the newest stable release of each major version (-min-major, 1 by default),
          at most -max of them (3), from the tags of the repository in -dir, or from -tags (lines of "tag commit", - is stdin)
assemble  writes the site: the root build, the build of each planned version in its folder, versions.json and /latest/
check     holds an assembled site to what its pages rely on
`)
}

func newFlags(name string, stderr io.Writer) *flag.FlagSet {
	fs := flag.NewFlagSet("docsversions "+name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	return fs
}

func cmdPlan(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	fs := newFlags("plan", stderr)
	dir := fs.String("dir", ".", "the repository to read the tags of")
	tagsFile := fs.String("tags", "", `read the tags from this file ("tag commit" on each line; - for stdin) and not from git`)
	minMajor := fs.Int("min-major", 1, "the first major version that has documentation of its own")
	max := fs.Int("max", 3, "how many major versions to publish, the newest first (0 is all of them)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	if *minMajor < 0 || *max < 0 {
		return errors.New("-min-major and -max are not negative")
	}
	var tags []Tag
	switch *tagsFile {
	case "":
		var err error
		if tags, err = ListTags(ctx, *dir); err != nil {
			return err
		}
	case "-":
		b, err := io.ReadAll(stdin)
		if err != nil {
			return err
		}
		tags = parseTags(string(b))
	default:
		b, err := os.ReadFile(*tagsFile)
		if err != nil {
			return err
		}
		tags = parseTags(string(b))
	}
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(Select(tags, *minMajor, *max))
}

func cmdAssemble(args []string, stdout, stderr io.Writer) error {
	fs := newFlags("assemble", stderr)
	root := fs.String("root", "", "the build of the development documentation")
	planFile := fs.String("plan", "", "the output of plan")
	snapshots := fs.String("snapshots", "", "the folder with the build of each planned version, in a folder of its id")
	out := fs.String("out", "", "where to write the site (new, or empty)")
	siteURL := fs.String("site-url", "https://surfmonkey.newfoundcodes.com", "the origin of the site (scheme and host), for the canonical links of /latest/")
	base := fs.String("base", "", "the path that the site is served under, when it is not the root of a domain")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	if *planFile == "" {
		return errors.New("-plan is needed")
	}
	b, err := os.ReadFile(*planFile)
	if err != nil {
		return err
	}
	var plan Plan
	if err := json.Unmarshal(b, &plan); err != nil {
		return fmt.Errorf("%s is not a plan: %w", *planFile, err)
	}
	manifest, err := Assemble(AssembleOptions{Root: *root, Snapshots: *snapshots, Plan: plan, Out: *out, SiteURL: *siteURL, Base: *base})
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "docsversions: wrote %s: %s\n", *out, describe(manifest))
	return nil
}

// describe says what a site has, for the log of a build.
func describe(m Manifest) string {
	parts := []string{"/ (development)"}
	for _, e := range m.Versions {
		if e.Kind == kindRelease {
			parts = append(parts, fmt.Sprintf("%s (%s)", e.Path, e.Release))
		}
	}
	if m.Latest != "" {
		parts = append(parts, "/latest/ → /"+m.Latest+"/")
	}
	return strings.Join(parts, ", ")
}

func cmdCheck(args []string, stdout, stderr io.Writer) error {
	fs := newFlags("check", stderr)
	site := fs.String("site", "", "the assembled site")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	if *site == "" {
		return errors.New("-site is needed")
	}
	problems := Check(*site)
	if len(problems) > 0 {
		for _, p := range problems {
			fmt.Fprintln(stderr, "  "+p)
		}
		return fmt.Errorf("%s has %d problem(s)", *site, len(problems))
	}
	fmt.Fprintf(stdout, "docsversions: %s is as its pages expect\n", *site)
	return nil
}
