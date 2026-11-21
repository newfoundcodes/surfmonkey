package config

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"time"
)

// Secrets can come from outside the configuration file in three ways:
//
//   - every SURFMONKEY_* environment variable has a SURFMONKEY_*_FILE twin
//     whose value is a path; the file's contents (trimmed) become the
//     value, which is how Docker and Kubernetes secrets are mounted;
//   - a secret-bearing field (API keys, passwords, signing secrets) whose
//     value starts with file: is replaced by the contents of that file;
//   - one that starts with exec: is replaced by the standard output of that
//     command (split on whitespace, no shell), for vaults and keychains.
//
// Fields that accept the providers are tagged `secret:"true"`; list fields
// accept one provider per entry, and a provider's output may hold several
// values separated by newlines or commas.

// FileSuffix is appended to an environment variable name to name a file.
const FileSuffix = "_FILE"

// ExecTimeout bounds exec: providers.
var ExecTimeout = 10 * time.Second

// ResolveSecrets replaces file: and exec: references in secret fields.
func ResolveSecrets(cfg *Config) error {
	var errs []string
	walkSecrets(reflect.ValueOf(cfg).Elem(), "", func(path string, v reflect.Value) {
		if err := resolveValue(path, v); err != nil {
			errs = append(errs, err.Error())
		}
	})
	if len(errs) > 0 {
		return fmt.Errorf("secret providers: %s", strings.Join(errs, "; "))
	}
	return nil
}

func walkSecrets(v reflect.Value, path string, visit func(string, reflect.Value)) {
	t := v.Type()
	for i := 0; i < t.NumField(); i++ {
		sf := t.Field(i)
		if !sf.IsExported() {
			continue
		}
		fv := v.Field(i)
		name := strings.Split(sf.Tag.Get("yaml"), ",")[0]
		if name == "" {
			name = strings.ToLower(sf.Name)
		}
		p := name
		if path != "" {
			p = path + "." + name
		}
		switch {
		case fv.Kind() == reflect.Struct && !isLeafType(fv.Type()):
			walkSecrets(fv, p, visit)
		case fv.Kind() == reflect.Slice && fv.Type().Elem().Kind() == reflect.Struct:
			for j := 0; j < fv.Len(); j++ {
				walkSecrets(fv.Index(j), fmt.Sprintf("%s[%d]", p, j), visit)
			}
		case sf.Tag.Get("secret") == "true":
			visit(p, fv)
		}
	}
}

func resolveValue(path string, v reflect.Value) error {
	switch v.Kind() {
	case reflect.String:
		out, err := resolveString(path, v.String())
		if err != nil {
			return err
		}
		if len(out) > 1 {
			return fmt.Errorf("%s: the provider returned %d values, one expected", path, len(out))
		}
		if len(out) == 1 {
			v.SetString(out[0])
		}
		return nil
	case reflect.Slice:
		if v.Type().Elem().Kind() != reflect.String {
			return nil
		}
		var resolved []string
		changed := false
		for i := 0; i < v.Len(); i++ {
			raw := v.Index(i).String()
			if !hasProvider(raw) {
				resolved = append(resolved, raw)
				continue
			}
			out, err := resolveString(fmt.Sprintf("%s[%d]", path, i), raw)
			if err != nil {
				return err
			}
			resolved = append(resolved, out...)
			changed = true
		}
		if changed {
			v.Set(reflect.ValueOf(resolved))
		}
		return nil
	}
	return nil
}

func hasProvider(raw string) bool {
	return strings.HasPrefix(raw, "file:") || strings.HasPrefix(raw, "exec:")
}

// resolveString expands one value; values without a provider come back as
// they are. A provider's output is split into entries on newlines and commas
// for list fields; scalar fields take the trimmed output whole.
func resolveString(path, raw string) ([]string, error) {
	switch {
	case strings.HasPrefix(raw, "file:"):
		p := strings.TrimSpace(strings.TrimPrefix(raw, "file:"))
		if p == "" {
			return nil, fmt.Errorf("%s: file: needs a path", path)
		}
		data, err := os.ReadFile(os.ExpandEnv(p))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		return splitSecret(string(data)), nil
	case strings.HasPrefix(raw, "exec:"):
		cmdline := strings.Fields(strings.TrimPrefix(raw, "exec:"))
		if len(cmdline) == 0 {
			return nil, fmt.Errorf("%s: exec: needs a command", path)
		}
		ctx, cancel := context.WithTimeout(context.Background(), ExecTimeout)
		defer cancel()
		cmd := exec.CommandContext(ctx, cmdline[0], cmdline[1:]...) //nolint:gosec // the operator's configuration names the command on purpose
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		cmd.Env = os.Environ()
		if err := cmd.Run(); err != nil {
			msg := strings.TrimSpace(stderr.String())
			if msg != "" {
				return nil, fmt.Errorf("%s: %s: %v: %s", path, cmdline[0], err, msg)
			}
			return nil, fmt.Errorf("%s: %s: %v", path, cmdline[0], err)
		}
		return splitSecret(stdout.String()), nil
	default:
		return []string{raw}, nil
	}
}

// splitSecret turns provider output into values: a single trimmed value for
// one-line output, or one value per non-empty line (commas also separate).
func splitSecret(s string) []string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	if !strings.ContainsAny(s, "\n,") {
		return []string{s}
	}
	var out []string
	for _, line := range strings.FieldsFunc(s, func(r rune) bool { return r == '\n' || r == '\r' || r == ',' }) {
		if line = strings.TrimSpace(line); line != "" {
			out = append(out, line)
		}
	}
	return out
}
