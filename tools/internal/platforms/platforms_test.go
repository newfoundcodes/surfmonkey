package platforms

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const sample = `# the platforms
linux/amd64   embedded
linux/arm64   embedded

# no browser to embed
freebsd/amd64 slim
`

func mustParse(t *testing.T, src string) List {
	t.Helper()
	l, err := Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestParseReadsOnePlatformPerLine(t *testing.T) {
	l := mustParse(t, sample)
	want := List{{"linux", "amd64", Embedded}, {"linux", "arm64", Embedded}, {"freebsd", "amd64", Slim}}
	if !reflect.DeepEqual(l, want) {
		t.Fatalf("got %v, want %v", l, want)
	}
	if got := l[2].String() + " " + l[2].Dash(); got != "freebsd/amd64 freebsd-amd64" {
		t.Errorf("a platform is written %q", got)
	}
}

func TestParseReadsALineThatEndsInCarriageReturn(t *testing.T) {
	// A checkout with the line endings of Windows: the kind must not carry the \r into its name.
	l := mustParse(t, strings.ReplaceAll(sample, "\n", "\r\n"))
	if len(l) != 3 || l[0].Kind != Embedded || l[2].Kind != Slim {
		t.Fatalf("got %v", l)
	}
}

func TestParseRefusesWhatReadersWouldReadDifferently(t *testing.T) {
	for name, tc := range map[string]struct{ src, want string }{
		"a platform twice":       {"linux/amd64 embedded\nlinux/amd64 slim\n", "already on line 1"},
		"an unknown kind":        {"linux/amd64 full\n", "not a kind of build"},
		"no kind":                {"linux/amd64\n", "not os/arch followed by"},
		"no architecture":        {"linux embedded\n", "not os/arch followed by"},
		"a third column":         {"linux/amd64 embedded yes\n", "not os/arch followed by"},
		"upper case":             {"Linux/amd64 embedded\n", "not os/arch followed by"},
		"nothing":                {"# nothing\n", "no platform is embedded"},
		"only platforms of slim": {"freebsd/amd64 slim\n", "no platform is embedded"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Parse(tc.src)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Parse(%q) = %v, want an error with %q", tc.src, err, tc.want)
			}
		})
	}
}

func TestSelectTakesWhatANameStandsFor(t *testing.T) {
	l := mustParse(t, sample)
	for name, want := range map[string][]string{
		"all":           {"linux/amd64", "linux/arm64", "freebsd/amd64"},
		"embedded":      {"linux/amd64", "linux/arm64"},
		"slim":          {"freebsd/amd64"},
		"linux":         {"linux/amd64", "linux/arm64"},
		"freebsd":       {"freebsd/amd64"},
		"linux/arm64":   {"linux/arm64"},
		"darwin":        nil,
		"linux/riscv64": nil,
		"":              nil,
	} {
		if got := l.Select(name).Strings(); !reflect.DeepEqual(got, want) && (len(got) != 0 || len(want) != 0) {
			t.Errorf("Select(%q) = %v, want %v", name, got, want)
		}
	}
	if got := l.OSes(); !reflect.DeepEqual(got, []string{"linux", "freebsd"}) {
		t.Errorf("OSes = %v", got)
	}
	if got := l.Arches("linux"); !reflect.DeepEqual(got, []string{"amd64", "arm64"}) {
		t.Errorf("Arches(linux) = %v", got)
	}
}

const workflow = `jobs:
  build:
    strategy:
      matrix:
        include:
          # platforms:start embedded (written by make platforms)
          - { goos: linux, goarch: amd64 }
          - { goos: stale, goarch: entry }
          # platforms:end
    steps:
      - run: echo
  bsd:
    strategy:
      matrix:
        include:
          # platforms:start slim
          # platforms:end
`

func TestRewriteWritesTheBlocksFromTheList(t *testing.T) {
	l := mustParse(t, sample)
	got, err := Rewrite(workflow, l)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(workflow, "          - { goos: linux, goarch: amd64 }\n          - { goos: stale, goarch: entry }\n",
		"          - { goos: linux, goarch: amd64 }\n          - { goos: linux, goarch: arm64 }\n", 1)
	want = strings.Replace(want, "          # platforms:start slim\n", "          # platforms:start slim\n          - { goos: freebsd, goarch: amd64 }\n", 1)
	if got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
	again, err := Rewrite(got, l)
	if err != nil || again != got {
		t.Fatalf("a text that is as it should be changed when it is written again (%v):\n%s", err, again)
	}
}

func TestRewriteLeavesATextWithNoBlockAlone(t *testing.T) {
	l := mustParse(t, sample)
	const text = "a: 1\n# platforms are listed in scripts/platforms\nb: [linux/amd64]\n"
	got, err := Rewrite(text, l)
	if err != nil || got != text {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestBlocksRefuseMarkersThatDoNotPair(t *testing.T) {
	for name, tc := range map[string]struct{ text, want string }{
		"an end with no start":   {"# platforms:end\n", "platforms:end with no platforms:start"},
		"a start never closed":   {"a\n# platforms:start all\nb\n", "never closed"},
		"a start inside a block": {"# platforms:start all\n# platforms:start slim\n# platforms:end\n", "inside the block"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Blocks(tc.text); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want an error with %q", err, tc.want)
			}
		})
	}
	// What the workflows say about a platform in a comment is not a marker.
	if blocks, err := Blocks("# the platforms:start of a block is a comment that names a selection\n"); err != nil || len(blocks) != 0 {
		t.Fatalf("%v, %v", blocks, err)
	}
}

func TestRewriteRefusesABlockThatNamesNothing(t *testing.T) {
	l := mustParse(t, sample)
	for _, name := range []string{"darwin", "riscv", "linux/riscv64"} {
		text := "# platforms:start " + name + "\n# platforms:end\n"
		if _, err := Rewrite(text, l); err == nil || !strings.Contains(err.Error(), "names no platform") {
			t.Errorf("a block of %q: %v", name, err)
		}
	}
}

func TestSyncWritesTheWorkflowsOfARepository(t *testing.T) {
	root := t.TempDir()
	write := func(rel, content string) {
		t.Helper()
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(File, sample)
	write(".github/workflows/ci.yml", workflow)
	write(".github/workflows/other.yml", "on: push\n")

	// Looking changes nothing and says what is wrong.
	mismatches, blocks, err := Sync(root, false)
	if err != nil || blocks != 2 || len(mismatches) != 1 {
		t.Fatalf("%v, %d blocks, %v", mismatches, blocks, err)
	}
	if m := mismatches[0]; m.Path != ".github/workflows/ci.yml" || m.Line != 8 || !strings.Contains(m.String(), "ci.yml:8") {
		t.Errorf("mismatch %+v", m)
	}
	if b, _ := os.ReadFile(filepath.Join(root, ".github/workflows/ci.yml")); string(b) != workflow {
		t.Fatal("looking changed the file")
	}

	// Writing says the same and fixes it, and then there is nothing to say.
	if mismatches, _, err = Sync(root, true); err != nil || len(mismatches) != 1 {
		t.Fatalf("%v, %v", mismatches, err)
	}
	if mismatches, _, err = Sync(root, false); err != nil || len(mismatches) != 0 {
		t.Fatalf("after writing: %v, %v", mismatches, err)
	}
	if b, _ := os.ReadFile(filepath.Join(root, ".github/workflows/ci.yml")); !strings.Contains(string(b), "goarch: arm64") || strings.Contains(string(b), "stale") {
		t.Fatalf("the file is\n%s", b)
	}
}

func TestSyncSaysWhereTheListOrABlockIsWrong(t *testing.T) {
	root := t.TempDir()
	if _, _, err := Sync(root, false); err == nil {
		t.Fatal("a repository with no list was accepted")
	}
	if err := os.MkdirAll(filepath.Join(root, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, File), []byte("linux/amd64 slim\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Sync(root, false); err == nil || !strings.Contains(err.Error(), File) {
		t.Fatalf("an unusable list: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, File), []byte(sample), 0o644); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, ".github", "workflows")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "broken.yml"), []byte("# platforms:start all\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Sync(root, false); err == nil || !strings.Contains(err.Error(), ".github/workflows/broken.yml") {
		t.Fatalf("a block that is never closed: %v", err)
	}
}
