package main

import (
	"bytes"
	"os"
	"regexp"
	"strings"
	"testing"
)

// The workflow and the script that it runs call this tool with flags, and they cannot be run here: a flag that is spelled
// differently in one of them is a run on GitHub that fails. Every call of a command in them is held to the flags that the
// command has.
func TestWhatTheWorkflowAndTheScriptAskOfTheTool(t *testing.T) {
	call := regexp.MustCompile(`docspreview"?\s+(unpack|files|pages|shoot|comment)\b([^\n]*)`)
	flagOf := regexp.MustCompile(`\s(-[a-z][a-z-]*)`)
	calls := 0
	for _, file := range []string{"../../.github/workflows/docs-preview.yml", "run.sh"} {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(data), "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), "#") {
				continue
			}
			for _, m := range call.FindAllStringSubmatch(line, -1) {
				calls++
				var usage bytes.Buffer
				run([]string{m[1], "-h"}, depsWith(newFakeGH()), strings.NewReader(""), &bytes.Buffer{}, &usage)
				flags := flagOf.FindAllStringSubmatch(m[2], -1)
				if len(flags) == 0 {
					t.Errorf("%s: `%s` is called without a flag in %q", file, m[1], line)
				}
				for _, f := range flags {
					if !strings.Contains(usage.String(), "\n  "+f[1]+" ") && !strings.Contains(usage.String(), "\n  "+f[1]+"\n") {
						t.Errorf("%s: `%s` has no flag %s (the line is %q)", file, m[1], f[1], strings.TrimSpace(line))
					}
				}
			}
		}
	}
	if calls < 6 {
		t.Errorf("only %d calls of the tool were found in the workflow and the script, and there are more", calls)
	}
}
