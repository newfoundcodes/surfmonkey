// Command docspreview shows what a pull request does to the documentation, with Surfmonkey.
//
//	docspreview unpack  -tar FILE -out DIR                               the site that the Docs run built, which is the work of the pull request
//	docspreview files   -head-sha SHA                                    the files that the pull request of a commit changes (gh, GH_TOKEN)
//	docspreview pages   -site DIR [-files FILE] [-max N]                 the pages of the built site that those files are, or change
//	docspreview shoot   -pages FILE -site-url URL -server URL -out DIR   screenshot them with a Surfmonkey server, and write a gallery
//	docspreview comment -manifest FILE -head-sha SHA                     tell the pull request (gh, GH_TOKEN)
//
// .github/workflows/docs-preview.yml runs them after the Docs workflow has built the site of a pull request. It is two jobs:
// the first renders a site that the pull request wrote, in a browser, with a token that can only read; the second has the
// right to comment and takes nothing from the first but manifest.json, which comment reads as the untrusted input it is.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/newfoundcodes/surfmonkey/tools/internal/prcomment"
)

// ghAPI is what the commands need of GitHub.
type ghAPI interface {
	prcomment.API
	ChangedFiles(pr int) ([]string, error)
}

// deps are the parts of the world that the commands use, so that the tests can replace them.
type deps struct {
	api    func(repo, author string) ghAPI
	client *http.Client
}

func realDeps() deps {
	return deps{
		api: func(repo, author string) ghAPI {
			return prcomment.GH{Repo: repo, Author: author, Marker: commentMarker}
		},
		client: &http.Client{Timeout: 3 * time.Minute},
	}
}

func main() {
	os.Exit(run(os.Args[1:], realDeps(), os.Stdin, os.Stdout, os.Stderr))
}

func run(args []string, d deps, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		usage(stderr)
		return 2
	}
	var err error
	switch args[0] {
	case "unpack":
		err = cmdUnpack(args[1:], stdout, stderr)
	case "files":
		err = cmdFiles(args[1:], d, stdout, stderr)
	case "pages":
		err = cmdPages(args[1:], stdin, stdout, stderr)
	case "shoot":
		err = cmdShoot(args[1:], d, stdout, stderr)
	case "comment":
		err = cmdComment(args[1:], d, stdout, stderr)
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
		_, _ = fmt.Fprintln(stderr, "docspreview:", err)
		return 1
	}
	return 0
}

func usage(w io.Writer) {
	_, _ = fmt.Fprint(w, `usage: go run ./tools/docspreview <command> [flags]

commands:
  unpack   write the site that a Docs run built (a tar) into a folder, taking nothing but files and folders
  files    print the files that the pull request of a commit changes (needs the gh CLI and GH_TOKEN)
  pages    print the pages of a built site that files are, or change, as JSON
  shoot    take the screenshots of pages with a Surfmonkey server and write the gallery
  comment  write what the preview shows on the pull requests of a commit (needs the gh CLI and GH_TOKEN)

run a command with -h for its flags
`)
}

// localRE is a server on this machine.
var localRE = regexp.MustCompile(`^http://(?:127\.0\.0\.1|localhost)(?::[0-9]{1,5})?$`)

func repoFlag(fs *flag.FlagSet) *string {
	return fs.String("repo", os.Getenv("GITHUB_REPOSITORY"), "owner/name of the repository (default $GITHUB_REPOSITORY)")
}

func checkRepoAndSHA(repo, sha string) error {
	if !prcomment.ValidSHA(sha) {
		return fmt.Errorf("-head-sha %q is not a commit hash", sha)
	}
	if !prcomment.ValidRepo(repo) {
		return fmt.Errorf("-repo %q is not owner/name", repo)
	}
	return nil
}

// ---------------------------------------------------------------------------
// unpack

func cmdUnpack(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("unpack", flag.ContinueOnError)
	fs.SetOutput(stderr)
	archive := fs.String("tar", "", "the artifact.tar of the github-pages artifact (required)")
	out := fs.String("out", "", "the folder to write the site into, which is empty or does not exist (required)")
	maxBytes := fs.Int64("max-bytes", defaultMaxBytes, "the most bytes of files")
	maxFiles := fs.Int("max-files", defaultMaxFiles, "the most files")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *archive == "" || *out == "" {
		return errors.New("-tar and -out are required")
	}
	f, err := os.Open(*archive)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	files, total, err := unpack(f, *out, *maxBytes, *maxFiles)
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintf(stdout, "unpacked %d files, %d bytes\n", files, total)
	return nil
}

// ---------------------------------------------------------------------------
// files

func cmdFiles(args []string, d deps, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("files", flag.ContinueOnError)
	fs.SetOutput(stderr)
	sha := fs.String("head-sha", "", "the commit that the Docs run built (required)")
	repo := repoFlag(fs)
	author := fs.String("author", "github-actions[bot]", "unused here; the same flag as comment")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := checkRepoAndSHA(*repo, *sha); err != nil {
		return err
	}
	api := d.api(*repo, *author)
	prs, err := api.PullRequests(*sha)
	if err != nil {
		return err
	}
	if len(prs) == 0 {
		_, _ = fmt.Fprintf(stderr, "no open pull request has the commit %s as its head\n", *sha)
		return nil
	}
	files, err := api.ChangedFiles(prs[0])
	if err != nil {
		return err
	}
	for _, f := range files {
		_, _ = fmt.Fprintln(stdout, f)
	}
	return nil
}

// ---------------------------------------------------------------------------
// pages

// pagesFile is what pages writes and shoot reads.
type pagesFile struct {
	Pages []string `json:"pages"`
	More  int      `json:"more"`
}

func cmdPages(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("pages", flag.ContinueOnError)
	fs.SetOutput(stderr)
	site := fs.String("site", "", "the folder of the built site (required)")
	files := fs.String("files", "", "a file with the changed files, one to a line (default: standard input)")
	limit := fs.Int("max", 10, "how many pages at most")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *site == "" {
		return errors.New("-site is required: the folder of the built site")
	}
	in := stdin
	if *files != "" {
		f, err := os.Open(*files)
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		in = f
	}
	text, err := io.ReadAll(io.LimitReader(in, 8<<20))
	if err != nil {
		return err
	}
	var changed []string
	for _, line := range strings.Split(string(text), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			changed = append(changed, line)
		}
	}
	exists := func(page string) bool {
		_, err := os.Stat(filepath.Join(*site, filepath.FromSlash(strings.TrimPrefix(page, "/")), "index.html"))
		return err == nil
	}
	sel := selectPages(changed, exists, *limit)
	out := pagesFile(sel)
	if out.Pages == nil {
		out.Pages = []string{}
	}
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(out)
}

// ---------------------------------------------------------------------------
// shoot

func cmdShoot(args []string, d deps, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("shoot", flag.ContinueOnError)
	fs.SetOutput(stderr)
	pages := fs.String("pages", "", "the JSON that pages wrote (required)")
	siteURL := fs.String("site-url", "http://127.0.0.1:4321", "where the built site is served")
	server := fs.String("server", "http://127.0.0.1:9876", "the Surfmonkey server")
	out := fs.String("out", "docs-preview", "where the screenshots, index.html and manifest.json are written")
	strict := fs.Bool("strict", false, "fail when a view could not be taken (without it only a run that took none fails: a page that cannot be rendered is told in the comment)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *pages == "" {
		return errors.New("-pages is required")
	}
	for _, u := range []string{*siteURL, *server} {
		if !localRE.MatchString(u) {
			return fmt.Errorf("%q is not a server on this machine: the pages that a pull request wrote are only rendered here", u)
		}
	}
	data, err := os.ReadFile(*pages)
	if err != nil {
		return err
	}
	var in pagesFile
	if err := json.Unmarshal(data, &in); err != nil {
		return fmt.Errorf("%s: %w", *pages, err)
	}
	for _, p := range in.Pages {
		if !pagePath.MatchString(p) {
			return fmt.Errorf("%q is not the address of a page", p)
		}
	}
	r := renderer{client: d.client, server: *server, siteURL: *siteURL}
	m, err := r.render(in.Pages, *out, in.More)
	if err != nil {
		return err
	}
	if err := writeGallery(*out, m); err != nil {
		return err
	}
	manifest, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(*out, "manifest.json"), append(manifest, '\n'), 0o644); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(stdout, "%d pages, %d views taken of %d\n", len(m.Pages), m.rendered(), len(m.Pages)*len(shotSpecs))
	for _, p := range m.Pages {
		for _, s := range p.Shots {
			if s.Error != "" {
				_, _ = fmt.Fprintf(stderr, "%s %s: %s\n", p.Path, s.Name, s.Error)
			}
		}
	}
	if len(m.Pages) > 0 && m.rendered() == 0 {
		return errors.New("not one view could be taken: is the server up, and does its URL policy allow localhost?")
	}
	if want := len(m.Pages) * len(shotSpecs); *strict && m.rendered() != want {
		return fmt.Errorf("%d of %d views could not be taken", want-m.rendered(), want)
	}
	return nil
}

// ---------------------------------------------------------------------------
// comment

func cmdComment(args []string, d deps, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("comment", flag.ContinueOnError)
	fs.SetOutput(stderr)
	manifest := fs.String("manifest", "", "manifest.json of the run that took the screenshots (required)")
	sha := fs.String("head-sha", "", "the commit that was rendered, which is the head of the pull requests to tell (required)")
	repo := repoFlag(fs)
	runURL := fs.String("run-url", "", "link to the run that has the artifact docs-preview")
	siteURL := fs.String("site-url", "", "link to the Docs run that built the site")
	author := fs.String("author", "github-actions[bot]", "the login that writes the comments, which is how the comment of an earlier run is found")
	dryRun := fs.Bool("dry-run", false, "print the comment and write nothing")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *manifest == "" || *sha == "" {
		return errors.New("-manifest and -head-sha are required")
	}
	if err := checkRepoAndSHA(*repo, *sha); err != nil {
		return err
	}
	for _, u := range []string{*runURL, *siteURL} {
		if u != "" && !prcomment.ValidLink(u) {
			return fmt.Errorf("%q is not an https link", u)
		}
	}
	f, err := os.Open(*manifest)
	if err != nil {
		return err
	}
	m, err := readManifest(f)
	_ = f.Close()
	if err != nil {
		return err
	}
	body := renderComment(m, *sha, *runURL, *siteURL)
	if *dryRun {
		_, err = fmt.Fprint(stdout, body)
		return err
	}
	return prcomment.Sync(d.api(*repo, *author), *sha, body, len(m.Pages) > 0, stdout)
}
