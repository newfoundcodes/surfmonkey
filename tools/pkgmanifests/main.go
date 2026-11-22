// Command pkgmanifests renders the manifests of the package managers that
// install Surfmonkey from its GitHub release: Homebrew, Scoop, winget and the
// AUR.
//
// A release publishes archives and installers together with a signed
// SHA256SUMS. The manifests of those package managers point at the files and
// carry their checksums, so for a release they differ from the templates in
// packaging/ only in the version, the release date and the checksums. This
// tool fills those in:
//
//	go run ./tools/pkgmanifests -version 1.2.3 -sums release/SHA256SUMS -out dist/manifests
//
// With -example in place of -sums the checksums are made up (the SHA-256 of
// each asset's name), which is how CI renders the templates on every change,
// and checks the result against the schemas of the package managers, without a
// release to read the checksums from.
//
// It is strict on purpose. It refuses a pre-release, a template that uses a
// placeholder it does not know, an asset that SHA256SUMS does not list, and a
// release URL in the output that does not name a listed asset, because the
// alternative is a manifest that fails for the first person who installs from
// it. Nothing is downloaded: SHA256SUMS is the signed record of the release.
package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// releaseURL is where the assets of a release are downloaded from.
const releaseURL = "https://github.com/newfoundcodes/surfmonkey/releases/download/"

// assets maps the placeholders that hold a checksum to the name of the release
// asset it is the checksum of; %s is the version. The names are the ones the
// build workflow gives the files (.github/workflows/build.yml).
var assets = map[string]string{
	"SHA256_LINUX_AMD64":       "surfmonkey-%s-linux-amd64.tar.gz",
	"SHA256_LINUX_ARM64":       "surfmonkey-%s-linux-arm64.tar.gz",
	"SHA256_DARWIN_AMD64":      "surfmonkey-%s-darwin-amd64.tar.gz",
	"SHA256_DARWIN_ARM64":      "surfmonkey-%s-darwin-arm64.tar.gz",
	"SHA256_WINDOWS_AMD64_ZIP": "surfmonkey-%s-windows-amd64.zip",
	"SHA256_WINDOWS_ARM64_ZIP": "surfmonkey-%s-windows-arm64.zip",
	"SHA256_WINDOWS_AMD64_MSI": "Surfmonkey-%s-windows-amd64.msi",
	"SHA256_WINDOWS_ARM64_MSI": "Surfmonkey-%s-windows-arm64.msi",
}

// manifest is a template and where its rendering goes. Both paths are
// slash-separated; the destination may contain @VERSION@.
type manifest struct {
	name     string // what to call it in messages
	template string // relative to the templates directory
	dest     string // relative to the output directory
}

var manifests = []manifest{
	{"Homebrew formula", "homebrew/surfmonkey.rb", "homebrew/surfmonkey.rb"},
	{"Scoop manifest", "scoop/surfmonkey.json", "scoop/surfmonkey.json"},
	{"winget version manifest", "winget/NewFoundCodes.Surfmonkey.yaml", "winget/manifests/n/NewFoundCodes/Surfmonkey/@VERSION@/NewFoundCodes.Surfmonkey.yaml"},
	{"winget installer manifest", "winget/NewFoundCodes.Surfmonkey.installer.yaml", "winget/manifests/n/NewFoundCodes/Surfmonkey/@VERSION@/NewFoundCodes.Surfmonkey.installer.yaml"},
	{"winget locale manifest", "winget/NewFoundCodes.Surfmonkey.locale.en-US.yaml", "winget/manifests/n/NewFoundCodes/Surfmonkey/@VERSION@/NewFoundCodes.Surfmonkey.locale.en-US.yaml"},
	{"AUR PKGBUILD", "aur/PKGBUILD", "aur/PKGBUILD"},
}

// aurFiles are the files the PKGBUILD installs besides the release archive.
// An AUR package carries its own sources, so they are copied next to the
// PKGBUILD, where @SHA256:<to>@ is their checksum.
var aurFiles = []struct{ from, to string }{
	{"linux/surfmonkey.service", "surfmonkey.service"},
	{"linux/config.yaml", "surfmonkey.config.yaml"},
	{"linux/surfmonkey.default", "surfmonkey.default"},
	{"aur/surfmonkey.sysusers", "surfmonkey.sysusers"},
	{"aur/surfmonkey.tmpfiles", "surfmonkey.tmpfiles"},
	{"aur/surfmonkey.install", "surfmonkey.install"},
}

var (
	stableVersion = regexp.MustCompile(`^\d+\.\d+\.\d+$`)
	dateFormat    = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
	hexSHA256     = regexp.MustCompile(`^[0-9a-f]{64}$`)
	// placeholder is @NAME@ or @SHA256:file@. It does not match an e-mail
	// address, which has a single @.
	placeholder = regexp.MustCompile(`@([A-Z][A-Z0-9_]*(?::[A-Za-z0-9_.\-]+)?)@`)
	// releaseAsset is a URL of an asset of a release: the version and the name.
	releaseAsset = regexp.MustCompile(regexp.QuoteMeta(releaseURL) + `v([^/\s"'$]+)/([A-Za-z0-9_.\-]+)`)
)

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "pkgmanifests:", err)
		os.Exit(1)
	}
}

func run(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("pkgmanifests", flag.ContinueOnError)
	version := fs.String("version", "", "release version without the leading v, for example 1.2.3 (required)")
	sums := fs.String("sums", "", "the release's SHA256SUMS file (this or -example is required)")
	example := fs.Bool("example", false, "use made-up checksums, the SHA-256 of each asset's name, to check the templates without a release")
	templates := fs.String("templates", "packaging", "directory with the manifest templates")
	out := fs.String("out", "dist/manifests", "directory to write the manifests to")
	date := fs.String("date", time.Now().UTC().Format("2006-01-02"), "release date, YYYY-MM-DD")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *version == "" {
		return errors.New("-version is required")
	}
	if (*sums == "") == !*example {
		return errors.New("give -sums with the SHA256SUMS of the release, or -example, and not both")
	}
	release := strings.TrimPrefix(*version, "v")
	checksums := exampleSums(release)
	if !*example {
		var err error
		if checksums, err = loadSums(*sums); err != nil {
			return err
		}
	}
	written, err := generate(*templates, *out, release, *date, checksums)
	for _, p := range written {
		fmt.Fprintln(stdout, p)
	}
	return err
}

// exampleSums lists the assets the templates need, each with the SHA-256 of
// its own name, so that a manifest that pairs a URL with another asset's
// checksum is visible in the output.
func exampleSums(version string) map[string]string {
	sums := make(map[string]string, len(assets))
	for _, pattern := range assets {
		name := strings.ReplaceAll(pattern, "%s", version)
		h := sha256.Sum256([]byte(name))
		sums[name] = hex.EncodeToString(h[:])
	}
	return sums
}

// loadSums reads the SHA256SUMS file at path.
func loadSums(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }() // read only: nothing is lost when closing fails
	sums, err := parseSums(f)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return sums, nil
}

// parseSums reads a sha256sum file: "<hex>  <name>" or "<hex> *<name>".
func parseSums(r io.Reader) (map[string]string, error) {
	sums := map[string]string{}
	sc := bufio.NewScanner(r)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		hash, name, ok := strings.Cut(line, " ")
		name = strings.TrimPrefix(strings.TrimSpace(name), "*")
		if !ok || name == "" || !hexSHA256.MatchString(hash) {
			return nil, fmt.Errorf("line %d is not a SHA-256 checksum line", n)
		}
		if _, dup := sums[name]; dup {
			return nil, fmt.Errorf("line %d: %s is listed twice", n, name)
		}
		sums[name] = hash
	}
	return sums, sc.Err()
}

// generate renders every manifest into out and returns the files it wrote.
func generate(templates, out, version, date string, sums map[string]string) ([]string, error) {
	if !stableVersion.MatchString(version) {
		return nil, fmt.Errorf("version %q is not a stable release (X.Y.Z); package managers only carry stable releases", version)
	}
	if !dateFormat.MatchString(date) {
		return nil, fmt.Errorf("date %q is not YYYY-MM-DD", date)
	}
	files := map[string][]byte{} // output name -> content of the copied AUR files
	vars := map[string]string{"VERSION": version, "RELEASE_DATE": date}
	for _, a := range aurFiles {
		b, err := os.ReadFile(filepath.Join(templates, filepath.FromSlash(a.from)))
		if err != nil {
			return nil, err
		}
		files[a.to] = b
		sum := sha256.Sum256(b)
		vars["SHA256:"+a.to] = hex.EncodeToString(sum[:])
	}

	type result struct {
		path    string
		content string
	}
	var results []result
	var problems []string
	for _, m := range manifests {
		b, err := os.ReadFile(filepath.Join(templates, filepath.FromSlash(m.template)))
		if err != nil {
			return nil, err
		}
		text, errs := render(string(b), vars, sums, version)
		for _, e := range errs {
			problems = append(problems, m.name+": "+e)
		}
		if len(errs) > 0 {
			continue
		}
		if err := validate(m.template, text); err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", m.name, err))
			continue
		}
		for _, e := range checkAssets(text, version, sums) {
			problems = append(problems, m.name+": "+e)
		}
		results = append(results, result{
			path:    filepath.Join(out, filepath.FromSlash(strings.ReplaceAll(m.dest, "@VERSION@", version))),
			content: text,
		})
	}
	if len(problems) > 0 {
		sort.Strings(problems)
		return nil, errors.New(strings.Join(problems, "\n"))
	}

	var written []string
	for _, r := range results {
		if err := writeFile(r.path, []byte(r.content)); err != nil {
			return written, err
		}
		written = append(written, r.path)
	}
	for _, a := range aurFiles {
		p := filepath.Join(out, "aur", a.to)
		if err := writeFile(p, files[a.to]); err != nil {
			return written, err
		}
		written = append(written, p)
	}
	return written, nil
}

// render replaces the placeholders of a template. It returns what it could not
// resolve, so that one run lists every problem.
func render(tmpl string, vars, sums map[string]string, version string) (string, []string) {
	var problems []string
	seen := map[string]bool{}
	text := placeholder.ReplaceAllStringFunc(tmpl, func(token string) string {
		name := strings.Trim(token, "@")
		if v, ok := vars[name]; ok {
			return v
		}
		if pattern, ok := assets[name]; ok {
			asset := fmt.Sprintf(pattern, version)
			if sum, ok := sums[asset]; ok {
				return sum
			}
			if !seen[name] {
				seen[name] = true
				problems = append(problems, fmt.Sprintf("%s is not listed in SHA256SUMS (needed for %s)", asset, token))
			}
			return token
		}
		if !seen[name] {
			seen[name] = true
			problems = append(problems, "unknown placeholder "+token)
		}
		return token
	})
	return text, problems
}

// validate checks that the rendering is still the kind of document it is.
func validate(template, text string) error {
	switch filepath.Ext(template) {
	case ".json":
		var v any
		if err := json.Unmarshal([]byte(text), &v); err != nil {
			return fmt.Errorf("not valid JSON: %w", err)
		}
	case ".yaml", ".yml":
		var v any
		if err := yaml.Unmarshal([]byte(text), &v); err != nil {
			return fmt.Errorf("not valid YAML: %w", err)
		}
	}
	return nil
}

// checkAssets verifies every release URL in a rendering: it must be of this
// release, and name an asset that SHA256SUMS lists. Interpolation written in
// the manifest's own language is resolved first.
func checkAssets(text, version string, sums map[string]string) []string {
	text = strings.NewReplacer("#{version}", version, "${pkgver}", version, "${_name}", "surfmonkey").Replace(text)
	var problems []string
	for _, m := range releaseAsset.FindAllStringSubmatch(text, -1) {
		if m[1] != version {
			problems = append(problems, fmt.Sprintf("%s is not of release %s", m[0], version))
		}
		if _, ok := sums[m[2]]; !ok {
			problems = append(problems, fmt.Sprintf("%s is not listed in SHA256SUMS", m[2]))
		}
	}
	return problems
}

func writeFile(path string, content []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, content, 0o644)
}
