package main

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

func cmdProfile(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprint(stdout, helpText(lookupCommand("profile"), nil))
		return 0
	}
	kind := strings.ToLower(args[0])
	fs, bind := newFlagSet("profile", stderr)
	var rf remoteFlags
	rf.register(bind, false)
	var out string
	var seconds int
	var text bool
	bind.String(&out, "o")
	bind.Int(&seconds, "seconds")
	bind.Bool(&text, "text")
	cfg, _, err := loadConfig(fs, args[1:])
	if err != nil {
		return configFailure(err, stderr)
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
		return unknownSub(stderr, lookupCommand("profile"), kind)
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
