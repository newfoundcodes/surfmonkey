package main

import (
	"strings"
	"testing"

	"github.com/newfoundcodes/surfmonkey/tools/internal/platforms"
)

// The manifests of the package managers hold the checksum of the archive or the installer of each platform that they install on.
// The systems that have a package manager here (Linux and macOS with Homebrew and the AUR, Windows with Scoop and winget) are
// the ones whose archives are named; the BSDs have the archives of the release and nothing to install them with.
func TestEveryArchiveAndInstallerHasAChecksumToFillIn(t *testing.T) {
	l, err := platforms.Read("../..")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{}
	for _, p := range l {
		key := "SHA256_" + strings.ToUpper(p.OS) + "_" + strings.ToUpper(p.Arch)
		switch p.OS {
		case "linux", "darwin":
			want[key] = "surfmonkey-%s-" + p.Dash() + ".tar.gz"
		case "windows":
			want[key+"_ZIP"] = "surfmonkey-%s-" + p.Dash() + ".zip"
			want[key+"_MSI"] = "Surfmonkey-%s-" + p.Dash() + ".msi"
		}
	}
	for key, name := range want {
		if got, ok := assets[key]; !ok || got != name {
			t.Errorf("assets[%q] is %q, and scripts/platforms builds %q", key, got, name)
		}
	}
	for key := range assets {
		if _, ok := want[key]; !ok {
			t.Errorf("assets has %q, and no platform of scripts/platforms has it", key)
		}
	}
}
