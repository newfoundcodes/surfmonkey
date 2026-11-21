package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

const profileUsage = `Usage: surfmonkey profile <kind> [flags]

Capture a Go profile from a running server through /debug/pprof (admin key
required; telemetry.pprof.enabled must be on).

Kinds:
  cpu           CPU profile over --seconds (default 30)
  heap          live heap allocations
  allocs        all allocations since start
  goroutine     goroutine stacks
  block         blocking profile (needs runtime.SetBlockProfileRate)
  mutex         mutex contention
  threadcreate  thread creation
  trace         execution trace over --seconds (default 5)

Flags:
  -o FILE           Output file (default surfmonkey-<kind>-<time>.pprof or .trace; - for stdout)
  --seconds N       Duration of cpu and trace captures
  --text            Print the profile as text (heap, allocs, goroutine, block, mutex, threadcreate) instead of saving it
  --url URL         Server base URL (default SURFMONKEY_URL, then the configured listen address)
  --key KEY         Admin API key (default SURFMONKEY_ADMIN_KEY, SURFMONKEY_API_KEY, then the configuration)
  --timeout D       Request timeout (default 30s, raised to cover --seconds)
  --insecure        Skip TLS certificate verification
  --config FILE     Configuration file (for the address and keys)

Analyse with: go tool pprof FILE   or   go tool trace FILE
`

func cmdProfile(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprint(stdout, profileUsage)
		return 0
	}
	kind := strings.ToLower(args[0])
	fs := flag.NewFlagSet("profile", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, profileUsage) }
	var rf remoteFlags
	rf.register(fs)
	var out string
	var seconds int
	var text bool
	fs.StringVar(&out, "o", "", "output file")
	fs.IntVar(&seconds, "seconds", 0, "capture duration for cpu and trace")
	fs.BoolVar(&text, "text", false, "print as text")
	cfg, _, err := loadConfig(fs, args[1:])
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		fmt.Fprintf(stderr, "configuration error: %v\n", err)
		return 2
	}
	var path string
	ext := ".pprof"
	switch kind {
	case "cpu", "profile":
		if seconds <= 0 {
			seconds = 30
		}
		path = "/debug/pprof/profile?seconds=" + strconv.Itoa(seconds)
	case "trace":
		if seconds <= 0 {
			seconds = 5
		}
		path = "/debug/pprof/trace?seconds=" + strconv.Itoa(seconds)
		ext = ".trace"
	case "heap", "allocs", "goroutine", "block", "mutex", "threadcreate":
		q := url.Values{}
		if text {
			q.Set("debug", "1")
		}
		path = "/debug/pprof/" + kind
		if len(q) > 0 {
			path += "?" + q.Encode()
		}
	default:
		fmt.Fprintf(stderr, "unknown profile kind %q\n\n%s", kind, profileUsage)
		return 2
	}
	if seconds > 0 && rf.timeout < time.Duration(seconds+15)*time.Second {
		rf.timeout = time.Duration(seconds+15) * time.Second
	}
	r := rf.connect(cfg)
	ctx, cancel := context.WithTimeout(context.Background(), rf.timeout)
	defer cancel()

	if text {
		if _, err := r.download(ctx, path, stdout); err != nil {
			fmt.Fprintln(stderr, explain(err))
			return 1
		}
		return 0
	}
	var w io.Writer
	var f *os.File
	if out == "-" {
		w = stdout
	} else {
		if out == "" {
			out = fmt.Sprintf("surfmonkey-%s-%s%s", kind, time.Now().Format("20060102-150405"), ext)
		}
		f, err = os.Create(out)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		w = f
	}
	if seconds > 0 && out != "-" {
		fmt.Fprintf(stderr, "capturing %s for %ds …\n", kind, seconds)
	}
	n, err := r.download(ctx, path, w)
	if f != nil {
		_ = f.Close()
	}
	if err != nil {
		if f != nil {
			_ = os.Remove(out)
		}
		fmt.Fprintln(stderr, explain(err))
		return 1
	}
	if out != "-" {
		tool := "go tool pprof"
		if ext == ".trace" {
			tool = "go tool trace"
		}
		fmt.Fprintf(stdout, "wrote %s (%d bytes); analyse with: %s %s\n", out, n, tool, out)
	}
	return 0
}
