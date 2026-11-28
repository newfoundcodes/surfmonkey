package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// releaseFiles names every file of a complete release of version.
func releaseFiles(version string) []string {
	var names []string
	for _, os := range []string{"linux", "darwin"} {
		for _, arch := range []string{"amd64", "arm64"} {
			names = append(names, fmt.Sprintf("surfmonkey-%s-%s-%s.tar.gz", version, os, arch))
		}
	}
	for _, arch := range []string{"amd64", "arm64"} {
		names = append(names, fmt.Sprintf("surfmonkey-%s-windows-%s.zip", version, arch))
		names = append(names, fmt.Sprintf("Surfmonkey-%s-windows-%s.msi", version, arch))
		names = append(names, fmt.Sprintf("surfmonkey_%s-1_%s.deb", strings.ReplaceAll(version, "-", "~"), arch))
		for _, os := range []string{"freebsd", "openbsd"} {
			names = append(names, fmt.Sprintf("surfmonkey-%s-%s-%s.tar.gz", version, os, arch))
		}
	}
	names = append(names,
		fmt.Sprintf("surfmonkey-%s-1.x86_64.rpm", strings.ReplaceAll(version, "-", "~")),
		fmt.Sprintf("surfmonkey-%s-1.aarch64.rpm", strings.ReplaceAll(version, "-", "~")),
	)
	for _, v := range []string{"intel", "apple-silicon", "universal"} {
		names = append(names, fmt.Sprintf("Surfmonkey-%s-macos-%s.pkg", version, v))
	}
	for _, n := range append([]string(nil), names...) {
		if strings.HasSuffix(n, ".tar.gz") || strings.HasPrefix(n, "surfmonkey-") && strings.HasSuffix(n, ".zip") {
			names = append(names, sbomName(n))
		}
	}
	for _, n := range singleAssets(version) {
		if n != sumsName && n != signatureName {
			names = append(names, n)
		}
	}
	return names
}

// writeRelease writes a complete release of version into a new folder, with its checksums and signature.
func writeRelease(t *testing.T, version string) string {
	t.Helper()
	dir := t.TempDir()
	names := releaseFiles(version)
	sort.Strings(names)
	lines := make([]string, 0, len(names))
	for _, n := range names {
		content := "the content of " + n + "\n"
		if err := os.WriteFile(filepath.Join(dir, n), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256([]byte(content))
		lines = append(lines, hex.EncodeToString(sum[:])+"  "+n)
	}
	write(t, dir, sumsName, strings.Join(lines, "\n")+"\n")
	write(t, dir, signatureName, `{"mediaType":"application/vnd.dev.sigstore.bundle.v0.3+json","messageSignature":{}}`)
	return dir
}

func write(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func mustCheck(t *testing.T, dir, version string) []string {
	t.Helper()
	problems, err := checkAssets(dir, version)
	if err != nil {
		t.Fatal(err)
	}
	return problems
}

func TestACompleteReleaseHasNoProblems(t *testing.T) {
	for _, v := range []string{"1.2.3", "1.3.0-rc.1"} {
		if p := mustCheck(t, writeRelease(t, v), v); len(p) != 0 {
			t.Fatalf("%s: %q", v, p)
		}
	}
}

func TestWhatIsWrongWithTheFilesOfARelease(t *testing.T) {
	const v = "1.2.3"
	cases := []struct {
		name   string
		change func(t *testing.T, dir string)
		want   string
	}{
		{"a file of the release is missing", func(t *testing.T, d string) { rm(t, d, "surfmonkey-1.2.3.tgz") }, "surfmonkey-1.2.3.tgz is missing"},
		{"the checksums are missing", func(t *testing.T, d string) { rm(t, d, sumsName) }, "SHA256SUMS is missing"},
		{"the signature is missing", func(t *testing.T, d string) { rm(t, d, signatureName) }, "SHA256SUMS.sigstore.json is missing"},
		{"the SBOM of the source is missing", func(t *testing.T, d string) { rm(t, d, "surfmonkey-1.2.3.source.cdx.json") }, "surfmonkey-1.2.3.source.cdx.json is missing"},
		{"an installer of one architecture is missing", func(t *testing.T, d string) { rm(t, d, "Surfmonkey-1.2.3-windows-arm64.msi") }, "no .msi installer for arm64"},
		{"a package is missing", func(t *testing.T, d string) { rm(t, d, "surfmonkey_1.2.3-1_arm64.deb") }, "no .deb package for arm64"},
		{"a universal package is missing", func(t *testing.T, d string) { rm(t, d, "Surfmonkey-1.2.3-macos-universal.pkg") }, "no .pkg installer for universal"},
		{"an archive is missing", func(t *testing.T, d string) { rm(t, d, "surfmonkey-1.2.3-darwin-arm64.tar.gz") }, "no archive for darwin-arm64"},
		{"a BSD archive is missing", func(t *testing.T, d string) { rm(t, d, "surfmonkey-1.2.3-openbsd-arm64.tar.gz") }, "no FreeBSD or OpenBSD archive for openbsd-arm64"},
		{"a binary has no SBOM", func(t *testing.T, d string) { rm(t, d, "surfmonkey-1.2.3-windows-amd64.cdx.json") }, "surfmonkey-1.2.3-windows-amd64.zip has no SBOM: surfmonkey-1.2.3-windows-amd64.cdx.json is missing"},
		{"a file of another release", func(t *testing.T, d string) { write(t, d, "surfmonkey-1.2.2-linux-amd64.tar.gz", "x") }, "surfmonkey-1.2.2-linux-amd64.tar.gz is not a file of a release"},
		{"a stray file", func(t *testing.T, d string) { write(t, d, "notes.md", "x") }, "notes.md is not a file of a release"},
		{"two packages for one architecture", func(t *testing.T, d string) { write(t, d, "surfmonkey_1.2.3-2_amd64.deb", "x") }, "are both the .deb package for amd64"},
		{"a folder", func(t *testing.T, d string) {
			if err := os.Mkdir(filepath.Join(d, "extra"), 0o755); err != nil {
				t.Fatal(err)
			}
		}, "extra is a folder"},
		{"a file that changed after the checksums", func(t *testing.T, d string) { write(t, d, "surfmonkey-1.2.3.tgz", "changed") }, "surfmonkey-1.2.3.tgz is not the file that SHA256SUMS names"},
		{"a file that the checksums leave out", func(t *testing.T, d string) {
			raw, _ := os.ReadFile(filepath.Join(d, sumsName))
			var keep []string
			for _, l := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
				if !strings.HasSuffix(l, "  surfmonkey-1.2.3.insomnia.json") {
					keep = append(keep, l)
				}
			}
			write(t, d, sumsName, strings.Join(keep, "\n")+"\n")
		}, "surfmonkey-1.2.3.insomnia.json is not in SHA256SUMS"},
		{"checksums of a file that is not there", func(t *testing.T, d string) {
			raw, _ := os.ReadFile(filepath.Join(d, sumsName))
			write(t, d, sumsName, string(raw)+strings.Repeat("0", 64)+"  gone.deb\n")
		}, "SHA256SUMS names gone.deb, which is not in the release"},
		{"a line that is not a checksum", func(t *testing.T, d string) {
			raw, _ := os.ReadFile(filepath.Join(d, sumsName))
			write(t, d, sumsName, string(raw)+"not a checksum\n")
		}, "SHA256SUMS line"},
		{"a file listed twice", func(t *testing.T, d string) {
			raw, _ := os.ReadFile(filepath.Join(d, sumsName))
			first := strings.SplitN(string(raw), "\n", 2)[0]
			write(t, d, sumsName, string(raw)+first+"\n")
		}, "lists "},
		{"a signature that is not a document", func(t *testing.T, d string) { write(t, d, signatureName, "garbage") }, "SHA256SUMS.sigstore.json is not a Sigstore bundle"},
		{"an empty signature document", func(t *testing.T, d string) { write(t, d, signatureName, "{}") }, "SHA256SUMS.sigstore.json is not a Sigstore bundle"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := writeRelease(t, v)
			tc.change(t, d)
			problems := mustCheck(t, d, v)
			if len(problems) == 0 {
				t.Fatalf("no problem found, want one with %q", tc.want)
			}
			for _, p := range problems {
				if strings.Contains(p, tc.want) {
					return
				}
			}
			t.Fatalf("want a problem with %q, got %q", tc.want, problems)
		})
	}
}

func rm(t *testing.T, dir, name string) {
	t.Helper()
	if err := os.Remove(filepath.Join(dir, name)); err != nil {
		t.Fatal(err)
	}
}

func TestAFolderThatDoesNotExistIsAnError(t *testing.T) {
	if _, err := checkAssets(filepath.Join(t.TempDir(), "nope"), "1.2.3"); err == nil {
		t.Fatal("no error")
	}
	if _, err := checkUploaded(filepath.Join(t.TempDir(), "nope"), strings.NewReader("[]")); err == nil {
		t.Fatal("no error")
	}
}

func TestStarModeAndWindowsLineEndingsInTheChecksums(t *testing.T) {
	h := strings.Repeat("a", 64)
	sums, problems := parseSums(h + " *one.zip\r\n\r\n" + h + "  two.zip\n")
	if len(problems) != 0 || sums["one.zip"] != h || sums["two.zip"] != h {
		t.Fatalf("%v %q", sums, problems)
	}
	_, problems = parseSums(h + "  dir/file\n" + strings.ToUpper(h) + "  upper\n")
	if len(problems) != 2 {
		t.Fatalf("a path and capital letters are not a checksum line: %q", problems)
	}
}

// listing is what the API says of the files of a folder.
func listing(t *testing.T, dir string, change func(a []map[string]any) []map[string]any) []byte {
	t.Helper()
	files, _, err := readFolder(dir)
	if err != nil {
		t.Fatal(err)
	}
	var assets []map[string]any
	for _, n := range sortedNames(files) {
		assets = append(assets, map[string]any{"name": n, "size": files[n].size, "state": "uploaded", "digest": "sha256:" + files[n].sha256})
	}
	if change != nil {
		assets = change(assets)
	}
	b, err := json.Marshal(assets)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestWhatGitHubHoldsIsWhatWasBuilt(t *testing.T) {
	dir := writeRelease(t, "1.2.3")
	cases := []struct {
		name   string
		change func(a []map[string]any) []map[string]any
		want   string
	}{
		{"everything uploaded", nil, ""},
		{"an asset that did not upload", func(a []map[string]any) []map[string]any { return a[1:] }, "was not uploaded"},
		{"an asset that was not built", func(a []map[string]any) []map[string]any {
			return append(a, map[string]any{"name": "extra.txt", "size": 1, "state": "uploaded"})
		}, "extra.txt is on the release page and was not built"},
		{"an asset listed twice", func(a []map[string]any) []map[string]any { return append(a, a[0]) }, "is on the release page twice"},
		{"a size that differs", func(a []map[string]any) []map[string]any { a[0]["size"] = 1; return a }, "bytes on the release page"},
		{"an upload that did not finish", func(a []map[string]any) []map[string]any { a[0]["state"] = "starter"; return a }, "is starter, not uploaded"},
		{"a digest that differs", func(a []map[string]any) []map[string]any {
			a[0]["digest"] = "sha256:" + strings.Repeat("0", 64)
			return a
		}, "its SHA-256 differs"},
		{"no digest, which older servers do not send", func(a []map[string]any) []map[string]any {
			for _, x := range a {
				delete(x, "digest")
				delete(x, "state")
			}
			return a
		}, ""},
		{"a digest of another kind is not compared", func(a []map[string]any) []map[string]any { a[0]["digest"] = "md5:00"; return a }, ""},
		{"no assets at all", func(a []map[string]any) []map[string]any { return nil }, "the release page has no assets"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw := listing(t, dir, tc.change)
			if string(raw) == "null" {
				raw = []byte("[]")
			}
			problems, err := checkUploaded(dir, bytes.NewReader(raw))
			if err != nil {
				t.Fatal(err)
			}
			if tc.want == "" {
				if len(problems) != 0 {
					t.Fatalf("%q", problems)
				}
				return
			}
			for _, p := range problems {
				if strings.Contains(p, tc.want) {
					return
				}
			}
			t.Fatalf("want a problem with %q, got %q", tc.want, problems)
		})
	}
}

func TestTheListingOfTheAssetsComesInEveryShapeOfGh(t *testing.T) {
	dir := writeRelease(t, "1.2.3")
	var all []map[string]any
	if err := json.Unmarshal(listing(t, dir, nil), &all); err != nil {
		t.Fatal(err)
	}
	var pages, lines bytes.Buffer
	for i := 0; i < len(all); i += 20 {
		end := min(i+20, len(all))
		b, _ := json.Marshal(all[i:end])
		pages.Write(b) // gh api --paginate prints the pages one after the other
	}
	for _, a := range all {
		b, _ := json.Marshal(a)
		lines.Write(b)
		lines.WriteString("\n") // --jq '.[]'
	}
	for name, in := range map[string]string{"pages": pages.String(), "lines": lines.String()} {
		problems, err := checkUploaded(dir, strings.NewReader(in))
		if err != nil || len(problems) != 0 {
			t.Fatalf("%s: %v %q", name, err, problems)
		}
	}
	for _, bad := range []string{"{", `[{"name": 3}]`, `{"name": 3}`} {
		if _, err := checkUploaded(dir, strings.NewReader(bad)); err == nil {
			t.Fatalf("%q is not a listing", bad)
		}
	}
}

func TestTheAssetsCommand(t *testing.T) {
	dir := writeRelease(t, "1.2.3")
	var out, errb bytes.Buffer
	if err := run([]string{"assets", "-dir", dir, "-version", "v1.2.3"}, &out, &errb); err != nil {
		t.Fatalf("%v\n%s", err, errb.String())
	}
	if !strings.Contains(out.String(), "files of release 1.2.3") {
		t.Fatal(out.String())
	}

	// The page after the upload.
	list := filepath.Join(t.TempDir(), "assets.json")
	if err := os.WriteFile(list, listing(t, dir, nil), 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := run([]string{"assets", "-dir", dir, "-version", "1.2.3", "-uploaded", list}, &out, &errb); err != nil || !strings.Contains(out.String(), "holds the files that were built") {
		t.Fatalf("%v\n%s\n%s", err, out.String(), errb.String())
	}

	// A problem is printed once per line, as a GitHub annotation there, and fails the command.
	rm(t, dir, "surfmonkey-1.2.3.tgz")
	t.Setenv("GITHUB_ACTIONS", "true")
	errb.Reset()
	err := run([]string{"assets", "-dir", dir, "-version", "1.2.3"}, &out, &errb)
	if err == nil || !strings.Contains(errb.String(), "::error::surfmonkey-1.2.3.tgz is missing") || !strings.Contains(errb.String(), "2 problem(s)") {
		t.Fatalf("%v\n%s", err, errb.String())
	}
	t.Setenv("GITHUB_ACTIONS", "")
	errb.Reset()
	if err := run([]string{"assets", "-dir", dir, "-version", "1.2.3"}, &out, &errb); err == nil || strings.Contains(errb.String(), "::error") || !strings.HasPrefix(errb.String(), "surfmonkey-1.2.3.tgz is missing") {
		t.Fatalf("%v\n%s", err, errb.String())
	}

	if err := run([]string{"assets", "-dir", dir}, &out, &errb); err == nil || !strings.Contains(err.Error(), "-version is required") {
		t.Fatalf("%v", err)
	}
	if err := run([]string{"assets", "-dir", filepath.Join(dir, "nope"), "-version", "1.2.3"}, &out, &errb); err == nil {
		t.Fatal("no error for a folder that is not there")
	}
	if err := run([]string{"assets", "-dir", dir, "-version", "1.2.3", "-uploaded", filepath.Join(dir, "nope.json")}, &out, &errb); err == nil {
		t.Fatal("no error for a listing that is not there")
	}
}
