package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/newfoundcodes/surfmonkey/internal/keys"
)

// stdinReader is replaced in tests.
var stdinReader io.Reader = os.Stdin

func cmdKeys(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, helpText(lookupCommand("keys"), nil))
		return 2
	}
	if args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprint(stdout, helpText(lookupCommand("keys"), nil))
		return 0
	}
	if code, ok := cmdKeysRemote(args[0], args[1:], stdout, stderr); ok {
		return code
	}
	switch args[0] {
	case "generate", "new":
		fs, bind := newFlagSet("keys generate", stderr)
		var name, scopes string
		var asJSON bool
		bind.String(&name, "name")
		bind.String(&scopes, "scopes")
		bind.Bool(&asJSON, "json")
		if err := fs.Parse(args[1:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return 0
			}
			return 2
		}
		var scopeList []string
		if scopes != "" {
			scopeList = strings.Split(scopes, ",")
		}
		normalised, err := keys.NormaliseScopes(scopeList)
		if err != nil {
			fmt.Fprintf(stderr, "keys: %v\n", err)
			return 2
		}
		if name != "" && !keys.ValidName(name) {
			fmt.Fprintln(stderr, "keys: names are 1-64 letters, digits, dots, underscores, hyphens or @")
			return 2
		}
		secret, err := keys.Generate()
		if err != nil {
			fmt.Fprintf(stderr, "keys: %v\n", err)
			return 1
		}
		hash := keys.Hash(secret)
		label := name
		if label == "" {
			label = "my-key"
		}
		if asJSON {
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
		return unknownSub(stderr, lookupCommand("keys"), args[0])
	}
}
