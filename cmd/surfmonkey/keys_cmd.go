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

Offline, no server needed:
  generate [--name NAME] [--scopes a,b] [--json]
      Print a fresh API key and the security.keys entry that stores only its
      sha256, ready to paste into the configuration file.
  hash <key>
      Print the sha256:<hex> form of an existing key for security.keys[].hash.
      Reads the key from standard input when the argument is "-".

Against a running server (needs an admin key):
  list                      Every named key with its scopes, expiry and last use
  get NAME...               Show keys
  create NAME [flags]       Mint a key; its secret is printed once
  update NAME [flags]       Change scopes, expiry, allowed hosts or metadata
  enable NAME...            Accept keys again
  disable NAME...           Refuse keys without deleting them
  rotate NAME [--grace D]   Issue a new secret; the old one keeps working for the grace period
  revoke NAME...            Delete keys created through the API

Flags of create and update:
  --scopes a,b      capture, sessions, cdp, admin (create defaults to capture,sessions)
  --expires-in D    Lifetime as a Go duration, e.g. 720h for 30 days
  --expires-at T    Absolute expiry (RFC 3339)
  --no-expiry       Remove the expiry (update)
  --hosts a,b       Host globs the key may navigate to
  --tenant NAME     Tenant the key belongs to (create; must exist in security.tenants)
  --meta K=V        Metadata; repeat for several (update replaces them all)
  --quiet           Print only the secret (create, rotate)

Scopes: capture (one-shot renders, batches, automation, jobs), sessions
(sessions and pages), cdp (raw DevTools passthrough), admin.

Keys defined in security.keys belong to the configuration file: change them
there and run "surfmonkey reload".
` + connectionHelp

func cmdKeys(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, keysUsage)
		return 2
	}
	if args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprint(stdout, keysUsage)
		return 0
	}
	if code, ok := cmdKeysRemote(args[0], args[1:], stdout, stderr); ok {
		return code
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
