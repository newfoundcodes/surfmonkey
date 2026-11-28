package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// The files that make a release trustworthy: the checksums of everything else, and the signature of the checksums.
const (
	sumsName      = "SHA256SUMS"
	signatureName = "SHA256SUMS.sigstore.json"
)

// assetKind is one family of files that a release page has to hold.
type assetKind struct {
	name     string   // what a problem calls it
	pattern  string   // regular expression with one group, the variant; {version} is the quoted version
	variants []string // the variants that have to be there, one file each
	archive  bool     // a binary archive: a CycloneDX SBOM named after it has to be there as well
}

// assetKinds is what build.yml and release.yml produce. A change to what they build is a change here, in the same
// pull request, and to the list of what a release holds in docs/src/content/docs/project/release-process.md.
var assetKinds = []assetKind{
	{"archive", `^surfmonkey-{version}-((?:linux|darwin)-(?:amd64|arm64))\.tar\.gz$`, []string{"linux-amd64", "linux-arm64", "darwin-amd64", "darwin-arm64"}, true},
	{"Windows archive", `^surfmonkey-{version}-(windows-(?:amd64|arm64))\.zip$`, []string{"windows-amd64", "windows-arm64"}, true},
	{"FreeBSD or OpenBSD archive", `^surfmonkey-{version}-((?:freebsd|openbsd)-(?:amd64|arm64))\.tar\.gz$`, []string{"freebsd-amd64", "freebsd-arm64", "openbsd-amd64", "openbsd-arm64"}, true},
	{".deb package", `^surfmonkey_.+_(amd64|arm64)\.deb$`, []string{"amd64", "arm64"}, false},
	{".rpm package", `^surfmonkey-.+\.(x86_64|aarch64)\.rpm$`, []string{"x86_64", "aarch64"}, false},
	{".msi installer", `^Surfmonkey-{version}-windows-(amd64|arm64)\.msi$`, []string{"amd64", "arm64"}, false},
	{".pkg installer", `^Surfmonkey-{version}-macos-(intel|apple-silicon|universal)\.pkg$`, []string{"intel", "apple-silicon", "universal"}, false},
}

// singleAssets are the files that a release has once.
func singleAssets(version string) []string {
	p := "surfmonkey-" + version
	return []string{
		sumsName, signatureName,
		p + ".source.cdx.json",
		p + ".browsers.lock.json",
		p + ".tgz",
		p + ".postman_collection.json", p + ".postman_environment.json", p + ".insomnia.json", p + ".bruno.zip",
		p + ".picker-chrome.zip", p + ".picker-firefox.zip", p + ".picker-bookmarklet.txt",
	}
}

// sbomName is the CycloneDX SBOM of a binary archive.
func sbomName(archive string) string {
	archive = strings.TrimSuffix(archive, ".tar.gz")
	archive = strings.TrimSuffix(archive, ".zip")
	return archive + ".cdx.json"
}

type localFile struct {
	size   int64
	sha256 string
}

// readFolder lists the files of a release folder with their sizes and hashes.
func readFolder(dir string) (map[string]localFile, []string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil, err
	}
	files := make(map[string]localFile, len(entries))
	var problems []string
	for _, e := range entries {
		if e.IsDir() {
			problems = append(problems, e.Name()+" is a folder, and a release holds files only")
			continue
		}
		f, err := os.Open(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, nil, err
		}
		h := sha256.New()
		n, err := io.Copy(h, f)
		_ = f.Close() // read only: a failure to close loses nothing
		if err != nil {
			return nil, nil, err
		}
		files[e.Name()] = localFile{size: n, sha256: hex.EncodeToString(h.Sum(nil))}
	}
	return files, problems, nil
}

func sortedNames(files map[string]localFile) []string {
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

var sumsLineRE = regexp.MustCompile(`^([0-9a-f]{64}) [ *]([^/\\]+)$`)

// parseSums reads a SHA256SUMS file: the hash of every file by name, and what is wrong with the file itself.
func parseSums(text string) (map[string]string, []string) {
	sums := map[string]string{}
	var problems []string
	for i, line := range strings.Split(text, "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" {
			continue
		}
		m := sumsLineRE.FindStringSubmatch(line)
		if m == nil {
			problems = append(problems, fmt.Sprintf("%s line %d is not a checksum line", sumsName, i+1))
			continue
		}
		if _, dup := sums[m[2]]; dup {
			problems = append(problems, fmt.Sprintf("%s lists %s twice", sumsName, m[2]))
			continue
		}
		sums[m[2]] = m[1]
	}
	return sums, problems
}

// checkAssets says what is wrong with the folder that is about to become the release of version: a file that is
// missing or that does not belong, a binary without its SBOM, a checksum that is not the file's, a file that the
// checksums leave out, or a signature that is not there. No problems means the page can be published.
func checkAssets(dir, version string) ([]string, error) {
	files, problems, err := readFolder(dir)
	if err != nil {
		return nil, err
	}
	names := sortedNames(files)
	known := map[string]bool{}

	for _, n := range singleAssets(version) {
		known[n] = true
		if _, ok := files[n]; !ok {
			problems = append(problems, n+" is missing")
		}
	}

	var archives []string
	for _, k := range assetKinds {
		re, err := regexp.Compile(strings.ReplaceAll(k.pattern, "{version}", regexp.QuoteMeta(version)))
		if err != nil {
			return nil, err
		}
		found := map[string]string{}
		for _, n := range names {
			m := re.FindStringSubmatch(n)
			if m == nil {
				continue
			}
			known[n] = true
			if prev, dup := found[m[1]]; dup {
				problems = append(problems, fmt.Sprintf("%s and %s are both the %s for %s", prev, n, k.name, m[1]))
			}
			found[m[1]] = n
			if k.archive {
				archives = append(archives, n)
			}
		}
		for _, v := range k.variants {
			if _, ok := found[v]; !ok {
				problems = append(problems, fmt.Sprintf("no %s for %s", k.name, v))
			}
		}
	}
	for _, a := range archives {
		s := sbomName(a)
		known[s] = true
		if _, ok := files[s]; !ok {
			problems = append(problems, fmt.Sprintf("%s has no SBOM: %s is missing", a, s))
		}
	}
	for _, n := range names {
		if !known[n] {
			problems = append(problems, n+" is not a file of a release")
		}
	}

	// The checksums cover every file, and every file is the one that they name.
	if raw, err := os.ReadFile(filepath.Join(dir, sumsName)); err == nil {
		sums, p := parseSums(string(raw))
		problems = append(problems, p...)
		for _, n := range names {
			if n == sumsName || n == signatureName {
				continue
			}
			want, ok := sums[n]
			switch {
			case !ok:
				problems = append(problems, fmt.Sprintf("%s is not in %s", n, sumsName))
			case want != files[n].sha256:
				problems = append(problems, fmt.Sprintf("%s is not the file that %s names", n, sumsName))
			}
		}
		listed := make([]string, 0, len(sums))
		for n := range sums {
			listed = append(listed, n)
		}
		sort.Strings(listed)
		for _, n := range listed {
			if _, ok := files[n]; !ok {
				problems = append(problems, fmt.Sprintf("%s names %s, which is not in the release", sumsName, n))
			}
		}
	}

	// What signs the checksums has to be there and to be a document; cosign checks the signature itself.
	if raw, err := os.ReadFile(filepath.Join(dir, signatureName)); err == nil {
		var doc map[string]json.RawMessage
		if err := json.Unmarshal(raw, &doc); err != nil || len(doc) == 0 {
			problems = append(problems, signatureName+" is not a Sigstore bundle")
		}
	}
	return problems, nil
}

// uploadedAsset is what the GitHub API says of an asset of a release.
type uploadedAsset struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	State  string `json:"state"`
	Digest string `json:"digest"`
}

// readUploaded reads the listing of a release's assets: one JSON array, several of them (what `gh api --paginate`
// prints, one per page) or one object per asset (with --jq '.[]').
func readUploaded(r io.Reader) ([]uploadedAsset, error) {
	dec := json.NewDecoder(r)
	var all []uploadedAsset
	for {
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			if errors.Is(err, io.EOF) {
				return all, nil
			}
			return nil, fmt.Errorf("the listing of the assets is not JSON: %w", err)
		}
		if strings.HasPrefix(strings.TrimSpace(string(raw)), "[") {
			var page []uploadedAsset
			if err := json.Unmarshal(raw, &page); err != nil {
				return nil, fmt.Errorf("the listing of the assets: %w", err)
			}
			all = append(all, page...)
			continue
		}
		var one uploadedAsset
		if err := json.Unmarshal(raw, &one); err != nil {
			return nil, fmt.Errorf("the listing of the assets: %w", err)
		}
		all = append(all, one)
	}
}

// checkUploaded compares the assets that GitHub holds with the folder that was uploaded: the same names, sizes and,
// where GitHub says it, hashes, every one of them finished uploading.
func checkUploaded(dir string, listing io.Reader) ([]string, error) {
	files, problems, err := readFolder(dir)
	if err != nil {
		return nil, err
	}
	assets, err := readUploaded(listing)
	if err != nil {
		return nil, err
	}
	if len(assets) == 0 {
		return append(problems, "the release page has no assets"), nil
	}
	seen := map[string]bool{}
	for _, a := range assets {
		if seen[a.Name] {
			problems = append(problems, a.Name+" is on the release page twice")
			continue
		}
		seen[a.Name] = true
		local, ok := files[a.Name]
		switch {
		case !ok:
			problems = append(problems, a.Name+" is on the release page and was not built")
		case a.State != "" && a.State != "uploaded":
			problems = append(problems, fmt.Sprintf("%s is %s, not uploaded", a.Name, a.State))
		case a.Size != local.size:
			problems = append(problems, fmt.Sprintf("%s is %d bytes on the release page and %d here", a.Name, a.Size, local.size))
		case strings.HasPrefix(a.Digest, "sha256:") && strings.TrimPrefix(a.Digest, "sha256:") != local.sha256:
			problems = append(problems, a.Name+" is not the file that was built: its SHA-256 differs")
		}
	}
	for _, n := range sortedNames(files) {
		if !seen[n] {
			problems = append(problems, n+" was not uploaded")
		}
	}
	return problems, nil
}
