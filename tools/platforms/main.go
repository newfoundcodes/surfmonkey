// Command platforms keeps what the workflows say about the platforms in step with scripts/platforms, the one list of them.
//
//	platforms list  [-repo .] [NAME...]
//	platforms sync  [-repo .]
//	platforms check [-repo .]
//
// list prints the os/arch of the platforms that the names stand for (all, embedded, slim, an operating system or an os/arch),
// every platform when there is none, as `scripts/build.sh --list` does. sync writes the matrices of .github/workflows that sit
// between `# platforms:start NAME` and `# platforms:end` from the list. check does not write: it says which matrix is not
// what sync would write, and exits with 1 when there is one, which is what `make platforms-check` and the tests of
// tools/ciconfig do, so that a platform cannot be added to the list and left out of a job.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/newfoundcodes/surfmonkey/tools/internal/platforms"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		usage(stderr)
		return 2
	}
	cmd, args := args[0], args[1:]
	switch cmd {
	case "help", "-h", "--help":
		usage(stdout)
		return 0
	case "list", "sync", "check":
	default:
		usage(stderr)
		fmt.Fprintf(stderr, "platforms: unknown command %q\n", cmd)
		return 2
	}
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	fs.SetOutput(stderr)
	repo := fs.String("repo", ".", "the root of the repository")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	var err error
	switch cmd {
	case "list":
		err = list(stdout, *repo, fs.Args())
	case "sync", "check":
		if fs.NArg() != 0 {
			fmt.Fprintf(stderr, "platforms: %s takes no arguments, got %q\n", cmd, fs.Args())
			return 2
		}
		return sync(stdout, stderr, *repo, cmd == "sync")
	}
	if err != nil {
		fmt.Fprintln(stderr, "platforms:", err)
		return 1
	}
	return 0
}

func usage(w io.Writer) {
	_, _ = fmt.Fprint(w, `usage: go run ./tools/platforms <command> [-repo DIR]

commands:
  list [NAME...]  print the os/arch that the names stand for (all, embedded, slim, an operating system, an os/arch)
  sync            write the matrices of .github/workflows that are written from scripts/platforms
  check           say which matrix is not what sync would write, and exit with 1 if there is one
`)
}

func list(w io.Writer, repo string, names []string) error {
	l, err := platforms.Read(repo)
	if err != nil {
		return err
	}
	if len(names) == 0 {
		names = []string{platforms.All}
	}
	seen := map[string]bool{}
	for _, name := range names {
		chosen := l.Select(name)
		if len(chosen) == 0 {
			return fmt.Errorf("%s is not a platform of %s (an os/arch, all, embedded, slim or an operating system)", name, platforms.File)
		}
		for _, p := range chosen {
			if !seen[p.String()] {
				seen[p.String()] = true
				fmt.Fprintln(w, p)
			}
		}
	}
	return nil
}

func sync(stdout, stderr io.Writer, repo string, write bool) int {
	mismatches, blocks, err := platforms.Sync(repo, write)
	if err != nil {
		fmt.Fprintln(stderr, "platforms:", err)
		return 1
	}
	if blocks == 0 {
		fmt.Fprintf(stderr, "platforms: no workflow has a block between platforms:start and platforms:end, and the matrices cannot be written from %s\n", platforms.File)
		return 1
	}
	switch {
	case len(mismatches) == 0:
		fmt.Fprintf(stdout, "the %d matrices of the workflows are written from %s\n", blocks, platforms.File)
	case write:
		for _, m := range mismatches {
			fmt.Fprintf(stdout, "wrote %s\n", m.Path)
		}
	default:
		for _, m := range mismatches {
			fmt.Fprintf(stderr, "%s\n", m)
		}
		fmt.Fprintf(stderr, "platforms: the matrices of %d workflow files are not what %s says; run make platforms\n", len(mismatches), platforms.File)
		return 1
	}
	return 0
}
