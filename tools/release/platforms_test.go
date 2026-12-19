package main

import (
	"sort"
	"strings"
	"testing"

	"github.com/newfoundcodes/surfmonkey/tools/internal/platforms"
)

// kindNamed is the family of assets that assetKinds names so.
func kindNamed(t *testing.T, name string) assetKind {
	t.Helper()
	for _, k := range assetKinds {
		if k.name == name {
			return k
		}
	}
	t.Fatalf("assetKinds has no %q", name)
	return assetKind{}
}

func sorted(s []string) []string {
	out := append([]string(nil), s...)
	sort.Strings(out)
	return out
}

// A release holds an archive for every platform that is built, and a package or an installer for every architecture of the
// systems that have one. scripts/platforms is the list of what is built; assetKinds is what the release tool asks the release
// page for, and a platform that is in one and not in the other makes a release that is complete when it is not, or never is.
func TestTheAssetsOfAReleaseAreTheOnesOfThePlatformsThatAreBuilt(t *testing.T) {
	l, err := platforms.Read("../..")
	if err != nil {
		t.Fatal(err)
	}
	var archives []string
	for _, k := range assetKinds {
		if k.archive {
			archives = append(archives, k.variants...)
		}
	}
	var want []string
	for _, p := range l {
		want = append(want, p.Dash())
	}
	if got, want := strings.Join(sorted(archives), " "), strings.Join(sorted(want), " "); got != want {
		t.Errorf("assetKinds asks for the archives %s and scripts/platforms builds %s", got, want)
	}

	rpmArch := map[string]string{"amd64": "x86_64", "arm64": "aarch64"}
	rpm := make([]string, 0, len(l.Arches("linux")))
	for _, arch := range l.Arches("linux") {
		name, ok := rpmArch[arch]
		if !ok {
			t.Fatalf("linux/%s is built, and the name that an .rpm gives its architecture is not known to this test or to assetKinds", arch)
		}
		rpm = append(rpm, name)
	}
	for kind, want := range map[string][]string{
		".deb package":   l.Arches("linux"),
		".rpm package":   rpm,
		".msi installer": l.Arches("windows"),
	} {
		if got, want := strings.Join(sorted(kindNamed(t, kind).variants), " "), strings.Join(sorted(want), " "); got != want {
			t.Errorf("assetKinds asks for the %s of %s and scripts/platforms builds %s", kind, got, want)
		}
	}
}
