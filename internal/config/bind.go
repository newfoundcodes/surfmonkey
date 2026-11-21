package config

import (
	"flag"
	"fmt"
	"os"
	"reflect"
	"strconv"
	"strings"
)

// Field describes one configurable leaf value.
type Field struct {
	// Path is the dotted YAML path, e.g. "server.port".
	Path string `json:"path"`
	// Env is the environment variable name, e.g. "SURFMONKEY_SERVER_PORT".
	Env string `json:"env"`
	// Flag is the command line flag name, e.g. "server.port".
	Flag string `json:"flag"`
	// Doc is the human readable description.
	Doc string `json:"doc"`
	// Type is the Go kind rendered for documentation ("string", "int", "bool", "duration", "list").
	Type string `json:"type"`
	// Default is the default value rendered as a string.
	Default string `json:"default"`
	// Live reports that a running server applies a change of this setting on
	// reload (SIGHUP or POST /api/v1/admin/reload) without a restart.
	Live bool `json:"live,omitempty"`
	// Choices lists the accepted values of an enumerated setting (the enum and
	// itemEnum tags); shell completion offers them.
	Choices []string `json:"-"`
	// FSPath is "file" or "dir" when the setting names a file system path
	// (the fspath tag); shell completion offers matching paths.
	FSPath string `json:"-"`

	value reflect.Value
}

// Fields walks the configuration and returns every leaf field together with
// metadata, in declaration order.
func Fields(cfg *Config) []Field {
	var out []Field
	walk(reflect.ValueOf(cfg).Elem(), "", EnvPrefix, func(f Field) { out = append(out, f) })
	return out
}

func walk(v reflect.Value, path, envPath string, visit func(Field)) {
	t := v.Type()
	for i := 0; i < t.NumField(); i++ {
		sf := t.Field(i)
		if !sf.IsExported() {
			continue
		}
		fv := v.Field(i)
		yamlName := strings.Split(sf.Tag.Get("yaml"), ",")[0]
		if yamlName == "" {
			yamlName = strings.ToLower(sf.Name)
		}
		p := yamlName
		if path != "" {
			p = path + "." + yamlName
		}
		envName := sf.Tag.Get("env")
		if envName == "" {
			envName = strings.ToUpper(toSnake(sf.Name))
		}
		e := envPath + "_" + envName
		if fv.Kind() == reflect.Struct && !isLeafType(fv.Type()) {
			walk(fv, p, e, visit)
			continue
		}
		// Lists of objects (security.tenants) have no flat form; they are
		// configured in YAML only.
		if fv.Kind() == reflect.Slice && fv.Type().Elem().Kind() == reflect.Struct {
			continue
		}
		flagName := toKebabPath(p)
		visit(Field{
			Path:    p,
			Env:     e,
			Flag:    flagName,
			Doc:     sf.Tag.Get("doc"),
			Type:    kindName(fv),
			Default: renderValue(fv),
			Live:    Live(p),
			Choices: choicesOf(sf),
			FSPath:  sf.Tag.Get("fspath"),
			value:   fv,
		})
	}
}

// choicesOf reads the accepted values of an enumerated field, or of the items
// of a list field, from its tags.
func choicesOf(sf reflect.StructField) []string {
	list := sf.Tag.Get("enum")
	if list == "" {
		list = sf.Tag.Get("itemEnum")
	}
	if list == "" {
		return nil
	}
	return strings.Split(list, ",")
}

func isLeafType(t reflect.Type) bool {
	return t == reflect.TypeOf(Duration(0))
}

// toKebabPath converts a dotted camelCase path ("browser.defaultViewport.width")
// into dotted kebab-case ("browser.default-viewport.width").
func toKebabPath(p string) string {
	parts := strings.Split(p, ".")
	for i, part := range parts {
		parts[i] = strings.ToLower(strings.ReplaceAll(toSnake(part), "_", "-"))
	}
	return strings.Join(parts, ".")
}

func toSnake(s string) string {
	var b strings.Builder
	for i, r := range s {
		if i > 0 && r >= 'A' && r <= 'Z' {
			prev := rune(s[i-1])
			if prev < 'A' || prev > 'Z' || (i+1 < len(s) && rune(s[i+1]) >= 'a' && rune(s[i+1]) <= 'z') {
				b.WriteByte('_')
			}
		}
		b.WriteRune(r)
	}
	return b.String()
}

func kindName(v reflect.Value) string {
	if v.Type() == reflect.TypeOf(Duration(0)) {
		return "duration"
	}
	switch v.Kind() {
	case reflect.Bool:
		return "bool"
	case reflect.Int, reflect.Int64, reflect.Int32:
		return "int"
	case reflect.Float64, reflect.Float32:
		return "float"
	case reflect.Slice:
		return "list"
	default:
		return "string"
	}
}

func renderValue(v reflect.Value) string {
	if v.Type() == reflect.TypeOf(Duration(0)) {
		return Duration(v.Int()).String()
	}
	switch v.Kind() {
	case reflect.Slice:
		parts := make([]string, v.Len())
		for i := 0; i < v.Len(); i++ {
			parts[i] = fmt.Sprint(v.Index(i).Interface())
		}
		return strings.Join(parts, ",")
	default:
		return fmt.Sprint(v.Interface())
	}
}

// setFromString parses raw into the field.
func setFromString(v reflect.Value, raw string) error {
	raw = strings.TrimSpace(raw)
	if v.Type() == reflect.TypeOf(Duration(0)) {
		var d Duration
		if err := d.UnmarshalText([]byte(raw)); err != nil {
			return err
		}
		v.Set(reflect.ValueOf(d))
		return nil
	}
	switch v.Kind() {
	case reflect.String:
		v.SetString(raw)
	case reflect.Bool:
		b, err := strconv.ParseBool(raw)
		if err != nil {
			return fmt.Errorf("invalid boolean %q", raw)
		}
		v.SetBool(b)
	case reflect.Int, reflect.Int64, reflect.Int32:
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			return fmt.Errorf("invalid integer %q", raw)
		}
		v.SetInt(n)
	case reflect.Float64, reflect.Float32:
		f, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			return fmt.Errorf("invalid number %q", raw)
		}
		v.SetFloat(f)
	case reflect.Slice:
		if v.Type().Elem().Kind() != reflect.String {
			return fmt.Errorf("unsupported slice type %s", v.Type())
		}
		if raw == "" {
			v.Set(reflect.MakeSlice(v.Type(), 0, 0))
			return nil
		}
		parts := splitList(raw)
		v.Set(reflect.ValueOf(parts))
	default:
		return fmt.Errorf("unsupported type %s", v.Type())
	}
	return nil
}

// splitList splits a comma or newline separated list, trimming blanks.
func splitList(raw string) []string {
	fields := strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == '\n' || r == ';' })
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		if f = strings.TrimSpace(f); f != "" {
			out = append(out, f)
		}
	}
	return out
}

// ApplyEnv overrides cfg with values from the environment. Every variable
// has a _FILE twin naming a file whose trimmed contents are the value.
func ApplyEnv(cfg *Config) error {
	return ApplyEnvFunc(cfg, os.LookupEnv)
}

// ApplyEnvFunc is ApplyEnv with a custom lookup, used by tests.
func ApplyEnvFunc(cfg *Config, lookup func(string) (string, bool)) error {
	var errs []string
	for _, f := range Fields(cfg) {
		raw, ok := lookup(f.Env)
		if !ok {
			path, hasFile := lookup(f.Env + FileSuffix)
			if !hasFile || strings.TrimSpace(path) == "" {
				continue
			}
			data, err := os.ReadFile(strings.TrimSpace(path))
			if err != nil {
				errs = append(errs, fmt.Sprintf("%s%s: %v", f.Env, FileSuffix, err))
				continue
			}
			raw = strings.TrimSpace(string(data))
		}
		if err := setFromString(f.value, raw); err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", f.Env, err))
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("invalid environment configuration: %s", strings.Join(errs, "; "))
	}
	return nil
}

// RegisterFlags registers one flag per leaf field on fs. Flags only override
// the configuration when they were explicitly set, so call ApplyFlags after
// fs.Parse.
func RegisterFlags(cfg *Config, fs *flag.FlagSet) {
	for _, f := range Fields(cfg) {
		usage := f.Doc
		if usage == "" {
			usage = f.Path
		}
		usage += fmt.Sprintf(" (env %s)", f.Env)
		fs.Func(f.Flag, usage, func(raw string) error {
			return setFromString(f.value, raw)
		})
	}
}

// docFor returns the doc tag of the field at the dotted path.
func docFor(path string) string {
	for _, f := range Fields(Default()) {
		if f.Path == path {
			return f.Doc
		}
	}
	// Section headers.
	var cfg Config
	t := reflect.TypeOf(cfg)
	parts := strings.Split(path, ".")
	for _, part := range parts {
		found := false
		for i := 0; i < t.NumField(); i++ {
			sf := t.Field(i)
			name := strings.Split(sf.Tag.Get("yaml"), ",")[0]
			if name == part {
				if sf.Type.Kind() == reflect.Struct {
					t = sf.Type
					found = true
					if part == parts[len(parts)-1] {
						return sf.Tag.Get("doc")
					}
				}
				break
			}
		}
		if !found {
			return ""
		}
	}
	return ""
}

// Load builds the effective configuration: defaults, then the profile, then
// the file at path (or a discovered file when path is empty and discover is
// true), then the environment. Flags are applied by the caller because they
// need a FlagSet.
func Load(path string, discover bool) (*Config, string, error) {
	return LoadWith(path, discover, "")
}

// LoadWith is Load with a profile named by the caller, which is the --profile
// flag: it wins over SURFMONKEY_PROFILE, which wins over the profile key of
// the file. The profile's values sit between the defaults and the file, so
// the file, the environment and flags override them.
func LoadWith(path string, discover bool, profile string) (*Config, string, error) {
	if path == "" {
		if env := os.Getenv(EnvPrefix + "_CONFIG"); env != "" {
			path = env
		} else if discover {
			path = DiscoverFile()
		}
	}
	name := strings.TrimSpace(profile)
	if name == "" {
		name = profileInEnv()
	}
	if name == "" && path != "" {
		name = profileInFile(path)
	}
	cfg := Default()
	if name != "" {
		if err := ApplyProfile(cfg, name); err != nil {
			return nil, path, err
		}
	}
	if path != "" {
		if err := LoadFile(cfg, path); err != nil {
			return nil, path, err
		}
	}
	if err := ApplyEnv(cfg); err != nil {
		return nil, path, err
	}
	// The file and the environment may name a profile too; the one that was
	// applied is the one that counts.
	cfg.Profile = name
	if err := ResolveSecrets(cfg); err != nil {
		return nil, path, err
	}
	return cfg, path, nil
}
