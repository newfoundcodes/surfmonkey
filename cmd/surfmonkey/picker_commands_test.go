package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/newfoundcodes/surfmonkey/internal/api"
)

// The element picker (tools/picker) writes a surfmonkey extract command for
// the request that it builds. This reads those commands the way a shell does,
// runs them, and asks whether the request that the command sends is the one
// that the picker has. The picker's own test checks that it writes the same
// commands; this one checks that the command line means them.
func TestCommandsOfTheElementPickerSendTheirRequest(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no shell to read the commands with")
	}
	raw, err := os.ReadFile(filepath.Join("..", "..", "tools", "picker", "testdata", "commands.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name    string          `json:"name"`
		Request json.RawMessage `json:"request"`
		CLI     string          `json:"cli"`
	}
	if err := json.Unmarshal(raw, &cases); err != nil || len(cases) < 5 {
		t.Fatalf("%d cases: %v", len(cases), err)
	}
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			if !strings.HasPrefix(c.CLI, "surfmonkey extract ") {
				t.Fatalf("not a surfmonkey extract command: %q", c.CLI)
			}
			// The shell reads the command; a function that prints its
			// arguments stands in for the program, one to a line of NUL.
			cmd := exec.Command(sh, "-c", `surfmonkey() { printf '%s\0' "$@"; }`+"\n"+c.CLI)
			out, err := cmd.Output()
			if err != nil {
				t.Fatalf("the shell does not read it: %v\n%s", err, c.CLI)
			}
			args := strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")

			// The request of the picker, as the API reads it: strictly.
			var want api.ExtractRequest
			dec := json.NewDecoder(bytes.NewReader(c.Request))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&want); err != nil {
				t.Fatalf("the request is not one of the API: %v\n%s", err, c.Request)
			}

			sent := standIn(t, 200, extractAnswer)
			if _, errOut, code := runCommand(t, "", args...); code != 0 {
				t.Fatalf("exit = %d\n%s\n%q", code, errOut, args)
			}
			var got api.ExtractRequest
			sent.decode(t, &got)
			if !reflect.DeepEqual(got, want) {
				g, _ := json.Marshal(got)
				t.Errorf("the command sends\n%s\nthe picker's request is\n%s\n%q", g, c.Request, args)
			}
		})
	}
}
