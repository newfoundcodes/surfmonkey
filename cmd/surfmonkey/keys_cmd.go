package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/newfoundcodes/surfmonkey/internal/keys"
)

// stdinReader is replaced in tests.
var stdinReader io.Reader = os.Stdin

const keysUsage = `Usage: surfmonkey keys <command>

Commands:
  generate [--name NAME] [--scopes a,b] [--json]
      Print a fresh API key and the security.keys entry that stores only its
      sha256, ready to paste into the configuration file.
  hash <key>
      Print the sha256:<hex> form of an existing key for security.keys[].hash.
      Reads the key from standard input when the argument is "-".

Scopes: capture (one-shot renders, batches, automation, jobs), sessions
(sessions and pages), cdp (raw DevTools passthrough), admin.
`

func cmdKeys(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprint(stderr, keysUsage)
		if len(args) == 0 {
			return 2
		}
		return 0
	}
	switch args[0] {
	case "generate", "new":
		fs := flag.NewFlagSet("keys generate", flag.ContinueOnError)
		fs.SetOutput(stderr)
		name := fs.String("name", "", "key name for the configuration entry")
		scopes := fs.String("scopes", "", "comma separated scopes (default capture,sessions)")
		asJSON := fs.Bool("json", false, "print JSON instead of YAML")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		var scopeList []string
		if *scopes != "" {
			scopeList = strings.Split(*scopes, ",")
		}
		normalised, err := keys.NormaliseScopes(scopeList)
		if err != nil {
			fmt.Fprintf(stderr, "keys: %v\n", err)
			return 2
		}
		if *name != "" && !keys.ValidName(*name) {
			fmt.Fprintln(stderr, "keys: names are 1-64 letters, digits, dots, underscores, hyphens or @")
			return 2
		}
		secret, err := keys.Generate()
		if err != nil {
			fmt.Fprintf(stderr, "keys: %v\n", err)
			return 1
		}
		hash := keys.Hash(secret)
		label := *name
		if label == "" {
			label = "my-key"
		}
		if *asJSON {
			_ = json.NewEncoder(stdout).Encode(map[string]any{"key": secret, "hash": hash, "name": label, "scopes": normalised})
			return 0
		}
		fmt.Fprintf(stdout, "# API key (shown once; give it to the client, do not store it):\n%s\n\n", secret)
		fmt.Fprintf(stdout, "# security.keys entry for the configuration file:\n  - name: %s\n    hash: %s\n", label, hash)
		if len(normalised) > 0 {
			fmt.Fprintf(stdout, "    scopes: [%s]\n", strings.Join(normalised, ", "))
		}
		return 0
	case "hash":
		if len(args) < 2 {
			fmt.Fprintln(stderr, "keys hash: a key argument (or -) is required")
			return 2
		}
		secret := args[1]
		if secret == "-" {
			data, err := io.ReadAll(io.LimitReader(stdinReader, 4096))
			if err != nil {
				fmt.Fprintf(stderr, "keys: %v\n", err)
				return 1
			}
			secret = strings.TrimSpace(string(data))
		}
		if secret == "" {
			fmt.Fprintln(stderr, "keys hash: empty key")
			return 2
		}
		fmt.Fprintln(stdout, keys.Hash(secret))
		return 0
	default:
		fmt.Fprintf(stderr, "keys: unknown command %q\n\n%s", args[0], keysUsage)
		return 2
	}
}
