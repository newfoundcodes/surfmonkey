package main

import (
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/api"
	"github.com/newfoundcodes/surfmonkey/internal/keys"
)

// keyFlags are the settings of a key that create and update share.
type keyFlags struct {
	scopes    string
	hosts     string
	tenant    string
	expiresIn string
	expiresAt string
	noExpiry  bool
	quiet     bool
	meta      map[string]string
}

func (k *keyFlags) register(fs *flag.FlagSet, update bool) {
	fs.StringVar(&k.scopes, "scopes", "", "comma separated scopes: capture, sessions, cdp, admin (empty restores the defaults on update)")
	fs.StringVar(&k.hosts, "hosts", "", "comma separated host globs the key may navigate to (empty removes the restriction on update)")
	fs.StringVar(&k.expiresIn, "expires-in", "", "lifetime as a Go duration, e.g. 720h")
	fs.StringVar(&k.expiresAt, "expires-at", "", "absolute expiry (RFC 3339)")
	fs.Func("meta", "metadata as KEY=VALUE; repeat for several (an empty value clears them on update)", func(v string) error {
		if k.meta == nil {
			k.meta = map[string]string{}
		}
		if v == "" {
			return nil
		}
		name, val, ok := strings.Cut(v, "=")
		if !ok || name == "" {
			return fmt.Errorf("%q is not KEY=VALUE", v)
		}
		k.meta[name] = val
		return nil
	})
	if update {
		fs.BoolVar(&k.noExpiry, "no-expiry", false, "remove the expiry")
		return
	}
	fs.StringVar(&k.tenant, "tenant", "", "tenant the key belongs to (must exist in security.tenants)")
	fs.BoolVar(&k.quiet, "quiet", false, "print only the secret")
}

// splitList splits a comma separated flag value. The result is never nil, so
// that an empty value is sent as an empty list (which clears the setting)
// and not as a missing one.
func splitList(v string) []string {
	out := []string{}
	for _, part := range strings.Split(v, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

// expiry resolves --expires-in and --expires-at into an absolute time.
func (k *keyFlags) expiry() (*time.Time, error) {
	switch {
	case k.expiresIn != "" && k.expiresAt != "":
		return nil, fmt.Errorf("use either --expires-in or --expires-at")
	case k.expiresIn != "":
		d, err := time.ParseDuration(k.expiresIn)
		if err != nil || d <= 0 {
			return nil, fmt.Errorf("--expires-in must be a positive Go duration such as 720h")
		}
		t := clock().Add(d).UTC()
		return &t, nil
	case k.expiresAt != "":
		t, err := time.Parse(time.RFC3339, k.expiresAt)
		if err != nil {
			return nil, fmt.Errorf("--expires-at must be an RFC 3339 time such as 2027-01-31T00:00:00Z")
		}
		return &t, nil
	}
	return nil, nil
}

// keyState summarises whether a key is accepted.
func keyState(k keys.Info) string {
	switch {
	case k.Disabled:
		return "disabled"
	case k.Expired:
		return "expired"
	case k.PreviousUntil != nil && k.PreviousUntil.After(clock()):
		return "rotating"
	}
	return "active"
}

func keyPath(name string) string { return "/api/v1/admin/keys/" + url.PathEscape(name) }

// cmdKeysRemote runs the commands that talk to a server; it reports false
// for a verb it does not know.
func cmdKeysRemote(verb string, args []string, stdout, stderr io.Writer) (int, bool) {
	switch verb {
	case "list", "ls":
		return keysList(args, stdout, stderr), true
	case "get", "show", "info":
		return keysGet(args, stdout, stderr), true
	case "create", "add":
		return keysCreate(args, stdout, stderr), true
	case "update", "set":
		return keysUpdate(args, stdout, stderr), true
	case "enable":
		return keysToggle(args, stdout, stderr, false), true
	case "disable":
		return keysToggle(args, stdout, stderr, true), true
	case "rotate":
		return keysRotate(args, stdout, stderr), true
	case "revoke", "delete", "rm":
		return keysRevoke(args, stdout, stderr), true
	}
	return 0, false
}

func keysList(args []string, stdout, stderr io.Writer) int {
	call, code, done := opsSetup("keys list", keysUsage, args, stdout, stderr, nil)
	if done {
		return code
	}
	var resp api.KeyListResponse
	data, err := call.call(http.MethodGet, "/api/v1/admin/keys", nil, &resp)
	if err != nil {
		return call.fail(err)
	}
	if call.json {
		prettyJSON(stdout, data)
		return 0
	}
	if len(resp.Keys) == 0 {
		fmt.Fprintln(stdout, "no named keys")
	} else {
		tw := newTable(stdout)
		fmt.Fprintln(tw, "NAME\tSOURCE\tSCOPES\tEXPIRES\tLAST USED\tTENANT\tSTATE")
		for _, k := range resp.Keys {
			used := "never"
			if k.LastUsedAt != nil {
				used = ago(*k.LastUsedAt) + " ago"
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", k.Name, k.Source, listOrDash(k.EffectiveScopes), until(k.ExpiresAt), used, dash(k.Tenant), keyState(k))
		}
		_ = tw.Flush()
	}
	if resp.File != "" {
		fmt.Fprintf(stdout, "keys created through the API are stored in %s\n", resp.File)
	}
	return 0
}

func keysGet(args []string, stdout, stderr io.Writer) int {
	call, code, done := opsSetup("keys get", keysUsage, args, stdout, stderr, nil)
	if done {
		return code
	}
	if !call.needOperand("a key name") {
		return 2
	}
	status := 0
	for _, name := range call.args {
		var info keys.Info
		data, err := call.call(http.MethodGet, keyPath(name), nil, &info)
		if err != nil {
			fmt.Fprintf(stderr, "%s: %s\n", name, explain(err))
			status = 1
			continue
		}
		if call.json {
			prettyJSON(stdout, data)
			continue
		}
		printKey(stdout, info)
	}
	return status
}

func printKey(w io.Writer, k keys.Info) {
	tw := newTable(w)
	row := func(name, v string) { fmt.Fprintf(tw, "%s:\t%s\n", name, v) }
	row("Name", k.Name)
	row("State", keyState(k))
	row("Source", k.Source)
	row("Scopes", listOrDash(k.EffectiveScopes))
	row("Expires", until(k.ExpiresAt))
	if k.Hint != "" {
		row("Secret starts", k.Hint)
	}
	if k.Tenant != "" {
		row("Tenant", k.Tenant)
	}
	if len(k.AllowedHosts) > 0 {
		row("Allowed hosts", strings.Join(k.AllowedHosts, ", "))
	}
	row("Created", ago(k.CreatedAt)+" ago")
	if k.RotatedAt != nil {
		row("Rotated", agoPtr(k.RotatedAt)+" ago")
	}
	if k.PreviousUntil != nil {
		row("Old secret", "accepted "+until(k.PreviousUntil))
	}
	if k.LastUsedAt != nil {
		last := agoPtr(k.LastUsedAt) + " ago"
		if k.LastUsedFrom != "" {
			last += " from " + k.LastUsedFrom
		}
		if k.LastUsedOp != "" {
			last += " (" + k.LastUsedOp + ")"
		}
		row("Last used", last)
	} else {
		row("Last used", "never")
	}
	for name, v := range k.Metadata {
		row("Metadata "+name, v)
	}
	_ = tw.Flush()
}

// secretNotice explains a freshly issued secret.
const secretNotice = "This is the only time the secret is shown; the server keeps only its hash.\n"

func keysCreate(args []string, stdout, stderr io.Writer) int {
	var f keyFlags
	call, code, done := opsSetup("keys create", keysUsage, args, stdout, stderr, func(fs *flag.FlagSet) { f.register(fs, false) })
	if done {
		return code
	}
	if !call.needOperand("a key name") {
		return 2
	}
	if len(call.args) > 1 {
		fmt.Fprintf(stderr, "keys create takes one name; got %q as well\n", call.args[1])
		return 2
	}
	name := call.args[0]
	if !keys.ValidName(name) {
		fmt.Fprintln(stderr, "keys: names are 1-64 letters, digits, dots, underscores, hyphens or @")
		return 2
	}
	scopes, err := keys.NormaliseScopes(splitList(f.scopes))
	if err != nil {
		fmt.Fprintf(stderr, "keys: %v\n", err)
		return 2
	}
	expires, err := f.expiry()
	if err != nil {
		fmt.Fprintf(stderr, "keys: %v\n", err)
		return 2
	}
	req := api.KeyCreateRequest{Name: name, Scopes: scopes, AllowedHosts: splitList(f.hosts), Tenant: f.tenant, Metadata: f.meta, ExpiresAt: expires}
	var resp api.KeyCreatedResponse
	data, err := call.call(http.MethodPost, "/api/v1/admin/keys", req, &resp)
	if err != nil {
		return call.fail(err)
	}
	return printIssued(call, data, resp, "created", f.quiet)
}

// printIssued shows a key together with its new secret.
func printIssued(call *opsCall, data []byte, resp api.KeyCreatedResponse, verb string, quiet bool) int {
	switch {
	case call.json:
		prettyJSON(call.stdout, data)
	case quiet:
		fmt.Fprintln(call.stdout, resp.Secret)
	default:
		fmt.Fprintf(call.stdout, "%s key %s (scopes %s, expires %s)\n\n  %s\n\n%s", strings.ToUpper(verb[:1])+verb[1:], resp.Key.Name, listOrDash(resp.Key.EffectiveScopes), until(resp.Key.ExpiresAt), resp.Secret, secretNotice)
	}
	return 0
}

func keysUpdate(args []string, stdout, stderr io.Writer) int {
	var f keyFlags
	call, code, done := opsSetup("keys update", keysUsage, args, stdout, stderr, func(fs *flag.FlagSet) { f.register(fs, true) })
	if done {
		return code
	}
	if !call.needOperand("a key name") {
		return 2
	}
	if len(call.args) > 1 {
		fmt.Fprintf(stderr, "keys update takes one name; got %q as well\n", call.args[1])
		return 2
	}
	var req api.KeyUpdateRequest
	changed := false
	if call.isSet("scopes") {
		scopes, err := keys.NormaliseScopes(splitList(f.scopes))
		if err != nil {
			fmt.Fprintf(stderr, "keys: %v\n", err)
			return 2
		}
		if scopes == nil {
			scopes = []string{} // an empty list restores the default scopes
		}
		req.Scopes = &scopes
		changed = true
	}
	if call.isSet("hosts") {
		hosts := splitList(f.hosts)
		req.AllowedHosts = &hosts
		changed = true
	}
	if call.isSet("meta") {
		meta := f.meta
		req.Metadata = &meta
		changed = true
	}
	expires, err := f.expiry()
	if err != nil {
		fmt.Fprintf(stderr, "keys: %v\n", err)
		return 2
	}
	switch {
	case f.noExpiry && expires != nil:
		fmt.Fprintln(stderr, "keys: --no-expiry cannot be combined with --expires-in or --expires-at")
		return 2
	case f.noExpiry:
		req.ClearExpiry, changed = true, true
	case expires != nil:
		req.ExpiresAt, changed = expires, true
	}
	if !changed {
		fmt.Fprintln(stderr, "keys update: nothing to change; give --scopes, --hosts, --meta, --expires-in, --expires-at or --no-expiry")
		return 2
	}
	return keyChange(call, call.args[0], req, "updated")
}

func keysToggle(args []string, stdout, stderr io.Writer, disable bool) int {
	name, verb := "keys enable", "enabled"
	if disable {
		name, verb = "keys disable", "disabled"
	}
	call, code, done := opsSetup(name, keysUsage, args, stdout, stderr, nil)
	if done {
		return code
	}
	if !call.needOperand("a key name") {
		return 2
	}
	status := 0
	for _, n := range call.args {
		if keyChange(call, n, api.KeyUpdateRequest{Disabled: &disable}, verb) != 0 {
			status = 1
		}
	}
	return status
}

// keyChange patches a key and reports the result.
func keyChange(call *opsCall, name string, req api.KeyUpdateRequest, verb string) int {
	var info keys.Info
	data, err := call.call(http.MethodPatch, keyPath(name), req, &info)
	if err != nil {
		fmt.Fprintf(call.stderr, "%s: %s\n", name, explain(err))
		return 1
	}
	if call.json {
		prettyJSON(call.stdout, data)
		return 0
	}
	fmt.Fprintf(call.stdout, "%s %s (scopes %s, expires %s, %s)\n", name, verb, listOrDash(info.EffectiveScopes), until(info.ExpiresAt), keyState(info))
	return 0
}

func keysRotate(args []string, stdout, stderr io.Writer) int {
	var grace string
	var quiet bool
	call, code, done := opsSetup("keys rotate", keysUsage, args, stdout, stderr, func(fs *flag.FlagSet) {
		fs.StringVar(&grace, "grace", "", "how long the old secret stays valid, as a Go duration (default security.keyRotationGrace; 0 ends it now)")
		fs.BoolVar(&quiet, "quiet", false, "print only the secret")
	})
	if done {
		return code
	}
	if !call.needOperand("a key name") {
		return 2
	}
	if len(call.args) > 1 {
		fmt.Fprintf(stderr, "keys rotate takes one name; got %q as well\n", call.args[1])
		return 2
	}
	if grace != "" {
		if d, err := time.ParseDuration(grace); err != nil || d < 0 {
			fmt.Fprintln(stderr, "keys: --grace must be a non-negative Go duration such as 30m")
			return 2
		}
	}
	var resp api.KeyCreatedResponse
	data, err := call.call(http.MethodPost, keyPath(call.args[0])+"/rotate", api.KeyRotateRequest{Grace: grace}, &resp)
	if err != nil {
		return call.fail(err)
	}
	if !call.json && !quiet && resp.Key.PreviousUntil != nil {
		fmt.Fprintf(stdout, "The old secret of %s is accepted %s.\n", resp.Key.Name, until(resp.Key.PreviousUntil))
	}
	return printIssued(call, data, resp, "rotated", quiet)
}

func keysRevoke(args []string, stdout, stderr io.Writer) int {
	call, code, done := opsSetup("keys revoke", keysUsage, args, stdout, stderr, nil)
	if done {
		return code
	}
	if !call.needOperand("a key name") {
		return 2
	}
	status := 0
	for _, name := range call.args {
		data, err := call.call(http.MethodDelete, keyPath(name), nil, nil)
		switch {
		case err != nil:
			fmt.Fprintf(stderr, "%s: %s\n", name, explain(err))
			status = 1
		case call.json:
			prettyJSON(stdout, data)
		default:
			fmt.Fprintf(stdout, "revoked %s\n", name)
		}
	}
	return status
}
