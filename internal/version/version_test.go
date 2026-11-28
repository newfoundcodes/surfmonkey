package version

import (
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
)

func TestGetFillsInWhatTheLinkerDidNotSet(t *testing.T) {
	info := Get()
	if info.Name != "surfmonkey" {
		t.Fatalf("name %q", info.Name)
	}
	for field, value := range map[string]string{
		"version": info.Version, "commit": info.Commit, "date": info.Date, "builtBy": info.BuiltBy,
		"goVersion": info.GoVersion, "os": info.OS, "arch": info.Arch, "compiler": info.Compiler,
	} {
		if value == "" {
			t.Errorf("%s is empty: %+v", field, info)
		}
	}
	if info.GoVersion != runtime.Version() || info.OS != runtime.GOOS || info.Arch != runtime.GOARCH {
		t.Errorf("the runtime is not what Get reports: %+v", info)
	}
}

func TestGetKeepsWhatTheLinkerSet(t *testing.T) {
	oldVersion, oldCommit, oldDate, oldBuiltBy := Version, Commit, Date, BuiltBy
	t.Cleanup(func() { Version, Commit, Date, BuiltBy = oldVersion, oldCommit, oldDate, oldBuiltBy })
	Version, Commit, Date, BuiltBy = "1.2.3", "abc1234", "2026-01-02T03:04:05Z", "ci"

	info := Get()
	if info.Version != "1.2.3" || info.Commit != "abc1234" || info.Date != "2026-01-02T03:04:05Z" || info.BuiltBy != "ci" {
		t.Fatalf("Get changed what the linker set: %+v", info)
	}
	if got := UserAgent(); got != "Surfmonkey/1.2.3" {
		t.Errorf("UserAgent = %q", got)
	}
	line := String()
	for _, want := range []string{"surfmonkey 1.2.3", "(abc1234)", "built 2026-01-02T03:04:05Z", "with " + runtime.Version(), "for " + runtime.GOOS + "/" + runtime.GOARCH} {
		if !strings.Contains(line, want) {
			t.Errorf("String() = %q, want it to contain %q", line, want)
		}
	}
}

func unset() Info {
	return Info{Version: "0.0.0-dev", Commit: "unknown", Date: "unknown"}
}

func TestTheVersionOfTheModuleStandsInForAnUnsetVersion(t *testing.T) {
	for _, tc := range []struct{ name, set, module, want string }{
		{"go install", "0.0.0-dev", "v1.4.0", "v1.4.0"},
		{"a build in a checkout", "0.0.0-dev", "(devel)", "0.0.0-dev"},
		{"no module version", "0.0.0-dev", "", "0.0.0-dev"},
		{"a version that the linker set", "1.2.3", "v1.4.0", "1.2.3"},
	} {
		info := unset()
		info.Version = tc.set
		applyBuildInfo(&info, &debug.BuildInfo{Main: debug.Module{Version: tc.module}})
		if info.Version != tc.want {
			t.Errorf("%s: version = %q, want %q", tc.name, info.Version, tc.want)
		}
	}
}

func TestTheCommitAndItsTimeComeFromTheCheckoutOnlyWhenUnset(t *testing.T) {
	settings := func(kv ...string) *debug.BuildInfo {
		bi := &debug.BuildInfo{}
		for i := 0; i < len(kv); i += 2 {
			bi.Settings = append(bi.Settings, debug.BuildSetting{Key: kv[i], Value: kv[i+1]})
		}
		return bi
	}
	for _, tc := range []struct {
		name         string
		start        Info
		bi           *debug.BuildInfo
		commit, date string
	}{
		{"both set by the checkout", unset(), settings("vcs.revision", "0123abc", "vcs.time", "2026-03-04T05:06:07Z"), "0123abc", "2026-03-04T05:06:07Z"},
		{"a time in another zone is written in UTC", unset(), settings("vcs.time", "2026-03-04T13:06:07+08:00"), "unknown", "2026-03-04T05:06:07Z"},
		{"a time that is not one", unset(), settings("vcs.time", "yesterday"), "unknown", "unknown"},
		{"empty values", unset(), settings("vcs.revision", "", "vcs.time", ""), "unknown", "unknown"},
		{"other settings", unset(), settings("-ldflags", "-s -w", "vcs", "git"), "unknown", "unknown"},
		{"what the linker set stays", Info{Version: "1", Commit: "linked", Date: "2020-01-01T00:00:00Z"}, settings("vcs.revision", "0123abc", "vcs.time", "2026-03-04T05:06:07Z"), "linked", "2020-01-01T00:00:00Z"},
	} {
		info := tc.start
		applyBuildInfo(&info, tc.bi)
		if info.Commit != tc.commit || info.Date != tc.date {
			t.Errorf("%s: commit %q, date %q; want %q, %q", tc.name, info.Commit, info.Date, tc.commit, tc.date)
		}
	}
}
