// Package version exposes build-time metadata for Surfmonkey.
//
// The variables are overridden at link time with -ldflags, for example:
//
//	go build -ldflags "-X github.com/newfoundcodes/surfmonkey/internal/version.Version=1.2.3"
package version

import (
	"fmt"
	"runtime"
	"runtime/debug"
	"time"
)

var (
	// Version is the semantic version of the build (for example "1.2.3").
	Version = "0.0.0-dev"
	// Commit is the git commit hash the binary was built from.
	Commit = "unknown"
	// Date is the RFC3339 build timestamp.
	Date = "unknown"
	// BuiltBy identifies the build pipeline or person.
	BuiltBy = "source"
)

// Info is the structured build information served by the API.
type Info struct {
	Name      string `json:"name" doc:"Product name."`
	Version   string `json:"version" doc:"Semantic version of the running build." example:"1.4.0"`
	Commit    string `json:"commit" doc:"Git commit hash the binary was built from."`
	Date      string `json:"date" doc:"Build timestamp (RFC3339)."`
	BuiltBy   string `json:"builtBy" doc:"Build pipeline or person that produced the binary."`
	GoVersion string `json:"goVersion" doc:"Go toolchain version used for the build."`
	OS        string `json:"os" doc:"Operating system the binary was built for."`
	Arch      string `json:"arch" doc:"CPU architecture the binary was built for."`
	Compiler  string `json:"compiler" doc:"Go compiler used."`
}

// Get returns the build information, falling back to module metadata when the
// linker did not set the variables.
func Get() Info {
	info := Info{
		Name:      "surfmonkey",
		Version:   Version,
		Commit:    Commit,
		Date:      Date,
		BuiltBy:   BuiltBy,
		GoVersion: runtime.Version(),
		OS:        runtime.GOOS,
		Arch:      runtime.GOARCH,
		Compiler:  runtime.Compiler,
	}
	if bi, ok := debug.ReadBuildInfo(); ok {
		applyBuildInfo(&info, bi)
	}
	return info
}

// applyBuildInfo fills in what the linker did not set from the information that the go command embeds in a binary:
// the version of the module for a "go install", and the commit and its time for a build in a git checkout.
func applyBuildInfo(info *Info, bi *debug.BuildInfo) {
	if info.Version == "0.0.0-dev" && bi.Main.Version != "" && bi.Main.Version != "(devel)" {
		info.Version = bi.Main.Version
	}
	for _, s := range bi.Settings {
		switch s.Key {
		case "vcs.revision":
			if info.Commit == "unknown" && s.Value != "" {
				info.Commit = s.Value
			}
		case "vcs.time":
			if info.Date == "unknown" && s.Value != "" {
				if t, err := time.Parse(time.RFC3339, s.Value); err == nil {
					info.Date = t.UTC().Format(time.RFC3339)
				}
			}
		}
	}
}

// String returns a one-line human readable description of the build.
func String() string {
	i := Get()
	return fmt.Sprintf("%s %s (%s) built %s with %s for %s/%s", i.Name, i.Version, i.Commit, i.Date, i.GoVersion, i.OS, i.Arch)
}

// UserAgent returns the default User-Agent suffix identifying Surfmonkey.
func UserAgent() string {
	return "Surfmonkey/" + Version
}
