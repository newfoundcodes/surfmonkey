package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// invoke runs the command with the arguments and what stdin has, and returns the exit code and what it wrote.
func invoke(t *testing.T, stdin string, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code = run(context.Background(), args, strings.NewReader(stdin), &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestTheCommandsAndTheirUsage(t *testing.T) {
	if code, _, stderr := invoke(t, ""); code != 2 || !strings.Contains(stderr, "usage:") {
		t.Fatalf("no command: %d %q", code, stderr)
	}
	if code, stdout, _ := invoke(t, "", "help"); code != 0 || !strings.Contains(stdout, "docsversions assemble") {
		t.Fatalf("help: %d %q", code, stdout)
	}
	if code, _, stderr := invoke(t, "", "bogus"); code != 2 || !strings.Contains(stderr, `unknown command "bogus"`) {
		t.Fatalf("an unknown command: %d %q", code, stderr)
	}
	for _, args := range [][]string{{"plan", "extra"}, {"assemble", "extra"}, {"check", "extra"}} {
		if code, _, stderr := invoke(t, "", args...); code != 1 || !strings.Contains(stderr, "unexpected argument") {
			t.Fatalf("%v: %d %q", args, code, stderr)
		}
	}
	if code, _, _ := invoke(t, "", "plan", "-h"); code != 0 {
		t.Fatalf("-h is not a failure: %d", code)
	}
}

func TestPlanReadsTagsFromStdinOrAFile(t *testing.T) {
	tags := "v1.0.0 aaa\nv1.4.2 bbb\nv2.0.0-rc.1 ccc\nv2.1.0 ddd\nnightly eee\n"
	code, stdout, stderr := invoke(t, tags, "plan", "-tags", "-")
	if code != 0 {
		t.Fatalf("%d %s", code, stderr)
	}
	var plan Plan
	if err := json.Unmarshal([]byte(stdout), &plan); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(ids(plan), " "); got != "v2=v2.1.0 v1=v1.4.2" {
		t.Fatalf("got %s", got)
	}
	file := filepath.Join(t.TempDir(), "tags")
	if err := os.WriteFile(file, []byte(tags), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, again, _ := invoke(t, "", "plan", "-tags", file, "-max", "1"); code != 0 || !strings.Contains(again, `"v2"`) || strings.Contains(again, `"v1"`) {
		t.Fatalf("-max 1: %d %s", code, again)
	}
	if code, none, _ := invoke(t, tags, "plan", "-tags", "-", "-min-major", "3"); code != 0 || !strings.Contains(none, `"versions": []`) {
		t.Fatalf("no version of 3 or later: %d %s", code, none)
	}
}

func TestPlanSaysWhatIsWrong(t *testing.T) {
	if code, _, stderr := invoke(t, "", "plan", "-tags", filepath.Join(t.TempDir(), "missing")); code != 1 || !strings.Contains(stderr, "docsversions:") {
		t.Fatalf("a file that is not there: %d %q", code, stderr)
	}
	if code, _, stderr := invoke(t, "", "plan", "-max", "-1"); code != 1 || !strings.Contains(stderr, "not negative") {
		t.Fatalf("a negative number: %d %q", code, stderr)
	}
	if code, _, stderr := invoke(t, "", "plan", "-dir", t.TempDir()); code != 1 || !strings.Contains(stderr, "git") {
		t.Fatalf("a folder that is no repository: %d %q", code, stderr)
	}
}

func TestAssembleAndCheckFromTheCommandLine(t *testing.T) {
	_, planJSON, _ := invoke(t, "v1.4.2 aaa\n", "plan", "-tags", "-")
	planFile := filepath.Join(t.TempDir(), "plan.json")
	if err := os.WriteFile(planFile, []byte(planJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	var plan Plan
	if err := json.Unmarshal([]byte(planJSON), &plan); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "site")
	code, stdout, stderr := invoke(t, "", "assemble", "-root", build(t, "dev"), "-plan", planFile, "-snapshots", snapshots(t, plan), "-out", out)
	if code != 0 {
		t.Fatalf("%d %s", code, stderr)
	}
	for _, must := range []string{"/ (development)", "/v1/ (1.4.2)", "/latest/ → /v1/"} {
		if !strings.Contains(stdout, must) {
			t.Errorf("the summary %q lacks %q", stdout, must)
		}
	}
	if code, stdout, _ := invoke(t, "", "check", "-site", out); code != 0 || !strings.Contains(stdout, "is as its pages expect") {
		t.Fatalf("check: %d %q", code, stdout)
	}
	if err := os.Remove(filepath.Join(out, "v1", "index.html")); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := invoke(t, "", "check", "-site", out); code != 1 || !strings.Contains(stderr, "v1 is listed and has no v1/index.html") || !strings.Contains(stderr, "1 problem") {
		t.Fatalf("a site with a version missing: %d %q", code, stderr)
	}
}

func TestAssembleAndCheckSayWhatIsMissing(t *testing.T) {
	if code, _, stderr := invoke(t, "", "assemble", "-root", "x"); code != 1 || !strings.Contains(stderr, "-plan is needed") {
		t.Fatalf("%d %q", code, stderr)
	}
	if code, _, stderr := invoke(t, "", "assemble", "-plan", filepath.Join(t.TempDir(), "none")); code != 1 || !strings.Contains(stderr, "docsversions:") {
		t.Fatalf("%d %q", code, stderr)
	}
	bad := filepath.Join(t.TempDir(), "plan.json")
	if err := os.WriteFile(bad, []byte("not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := invoke(t, "", "assemble", "-plan", bad); code != 1 || !strings.Contains(stderr, "is not a plan") {
		t.Fatalf("%d %q", code, stderr)
	}
	good := filepath.Join(t.TempDir(), "plan.json")
	if err := os.WriteFile(good, []byte(`{"versions":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := invoke(t, "", "assemble", "-plan", good, "-root", t.TempDir(), "-out", filepath.Join(t.TempDir(), "o")); code != 1 || !strings.Contains(stderr, "has no index.html") {
		t.Fatalf("%d %q", code, stderr)
	}
	if code, _, stderr := invoke(t, "", "check"); code != 1 || !strings.Contains(stderr, "-site is needed") {
		t.Fatalf("%d %q", code, stderr)
	}
	if code, _, stderr := invoke(t, "", "check", "-site", t.TempDir()); code != 1 || !strings.Contains(stderr, "versions.json is missing") {
		t.Fatalf("%d %q", code, stderr)
	}
}
