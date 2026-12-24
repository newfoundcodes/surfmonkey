package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

// syncBuffer is a buffer that the server writes to while the test reads it.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func TestTheCommands(t *testing.T) {
	var out, errs bytes.Buffer
	ctx := context.Background()
	if code := run(ctx, nil, &out, &errs); code != 2 || !strings.Contains(errs.String(), "usage:") {
		t.Errorf("no command: %d %q", code, errs.String())
	}
	errs.Reset()
	if code := run(ctx, []string{"frobnicate"}, &out, &errs); code != 2 || !strings.Contains(errs.String(), `unknown command "frobnicate"`) {
		t.Errorf("unknown command: %d %q", code, errs.String())
	}
	for _, arg := range []string{"help", "-h", "--help"} {
		out.Reset()
		if code := run(ctx, []string{arg}, &out, &errs); code != 0 || !strings.Contains(out.String(), "docsfeedback serve") {
			t.Errorf("%s: %d %q", arg, code, out.String())
		}
	}
	errs.Reset()
	if code := run(ctx, []string{"serve", "-h"}, &out, &errs); code != 0 || !strings.Contains(errs.String(), "-retention") {
		t.Errorf("serve -h: %d %q", code, errs.String())
	}
}

func TestOrigins(t *testing.T) {
	got, err := origins(" https://docs.example.test/ , http://127.0.0.1:4321,https://Docs.Example.test ")
	if err != nil || strings.Join(got, " ") != "https://docs.example.test http://127.0.0.1:4321 https://Docs.Example.test" {
		t.Errorf("origins = %v, %v", got, err)
	}
	for _, bad := range []string{"", " , ", "docs.example.test", "ftp://docs.example.test", "https://", "https://docs.example.test/path", "https://user@docs.example.test", "https://docs.example.test?x=1", "https://docs.example.test#x", "*"} {
		if got, err := origins(bad); err == nil {
			t.Errorf("origins(%q) = %v, nil; want an error", bad, got)
		}
	}
}

func TestFlagsAreChecked(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "f.db")
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"serve", "-retention", "0"}, "-retention is at least one day"},
		{[]string{"serve", "-origin", "docs.example.test"}, "is not an origin"},
		{[]string{"serve", "stray"}, `unexpected argument "stray"`},
		{[]string{"serve", "-no-such-flag"}, "flag provided but not defined"},
		{[]string{"serve", "-db", dir, "-addr", "127.0.0.1:0"}, "prepare"},
		{[]string{"report", "-db", db}, "there is no database at"},
		{[]string{"report", "-days", "0"}, "are at least 1"},
		{[]string{"report", "stray"}, `unexpected argument "stray"`},
	}
	for _, tc := range cases {
		var out, errs bytes.Buffer
		if code := run(context.Background(), tc.args, &out, &errs); code != 1 || !strings.Contains(errs.String(), tc.want) {
			t.Errorf("%v: exit %d, stderr %q; want 1 and %q", tc.args, code, errs.String(), tc.want)
		}
	}
	// An address that is taken.
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()
	var out, errs bytes.Buffer
	// The words after "bind:" are the operating system's.
	refusal := "listen tcp " + taken.Addr().String() + ": bind:"
	if code := run(context.Background(), []string{"serve", "-db", db, "-addr", taken.Addr().String()}, &out, &errs); code != 1 || !strings.Contains(errs.String(), refusal) {
		t.Errorf("an address that is taken: exit %d, %q", code, errs.String())
	}
}

// TestServeAndReport runs the server as a person would, sends a vote and a search to it as the browser of the site does, and reads
// the report with the command.
func TestServeAndReport(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "feedback.db")

	// Rows from long ago, which the server deletes when it starts.
	old, err := OpenStore(db)
	if err != nil {
		t.Fatal(err)
	}
	if err := old.AddFeedback(context.Background(), "2020-01-01", "/old/", "en", false, "ancient"); err != nil {
		t.Fatal(err)
	}
	if err := old.AddSearch(context.Background(), "2020-01-01", "ancient", "en", 0); err != nil {
		t.Fatal(err)
	}
	_ = old.Close()

	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	var out, errs syncBuffer
	done := make(chan int, 1)
	go func() {
		done <- run(ctx, []string{"serve", "-addr", "127.0.0.1:0", "-db", db, "-origin", site, "-retention", "30"}, &out, &errs)
	}()
	var base string
	for range 200 {
		if m := regexp.MustCompile(`listening on (127\.0\.0\.1:\d+)`).FindStringSubmatch(out.String()); m != nil {
			base = "http://" + m[1]
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if base == "" {
		t.Fatalf("the server did not say where it listens: %q %q", out.String(), errs.String())
	}
	if !strings.Contains(out.String(), "for 30 days") || !strings.Contains(out.String(), site) {
		t.Errorf("the server did not say what it keeps and for whom: %q", out.String())
	}

	post := func(path, body string) int {
		req, _ := http.NewRequest(http.MethodPost, base+path, strings.NewReader(body))
		req.Header.Set("Origin", site)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if code := post("/v1/feedback", `{"page":"/guides/pdf/","helpful":false,"comment":"no example of a footer"}`); code != 204 {
		t.Errorf("vote: %d", code)
	}
	if code := post("/v1/search", `{"query":"footer template","results":0}`); code != 204 {
		t.Errorf("search: %d", code)
	}
	resp, err := http.Get(base + "/healthz")
	if err != nil || resp.StatusCode != 200 {
		t.Errorf("healthz: %v %v", resp, err)
	} else {
		resp.Body.Close()
	}

	var report, rerrs bytes.Buffer
	if code := run(context.Background(), []string{"report", "-db", db, "-days", "7", "-min-votes", "1", "-json"}, &report, &rerrs); code != 0 {
		t.Fatalf("report: %d %s", code, rerrs.String())
	}
	var r Report
	if err := json.Unmarshal(report.Bytes(), &r); err != nil {
		t.Fatal(err)
	}
	if r.Votes != 1 || len(r.Pages) != 1 || r.Pages[0].Page != "/guides/pdf/" || len(r.NoResults) != 1 || r.NoResults[0].Query != "footer template" {
		t.Errorf("report = %+v", r)
	}
	report.Reset()
	if code := run(context.Background(), []string{"report", "-db", db, "-days", "7", "-min-votes", "1"}, &report, &rerrs); code != 0 || !strings.Contains(report.String(), "no example of a footer") {
		t.Errorf("text report: %d %s", code, report.String())
	}

	stop()
	select {
	case code := <-done:
		if code != 0 {
			t.Errorf("the server stopped with %d: %s", code, errs.String())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the server did not stop when it was told to")
	}

	// What was from 2020 is gone, and what was sent is there.
	store, err := OpenStore(db)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if f, s, err := store.Count(context.Background()); err != nil || f != 1 || s != 1 {
		t.Errorf("%d votes and %d searches are kept, want 1 and 1: the old ones go when the server starts (%v)", f, s, err)
	}
	if strings.Contains(errs.String(), "127.0.0.1") {
		t.Errorf("a log line has an address in it: %q", errs.String())
	}
}
