package cmd

import (
	"bytes"
	"runtime/debug"
	"strings"
	"testing"
)

func TestVersionOutput(t *testing.T) {
	root := newRootCmd(BuildInfo{Version: "1.2.3", Commit: "abc", Date: "2026-01-01"})
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetArgs([]string{"version"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(out.String()); got != "dittybag 1.2.3 (abc, 2026-01-01)" {
		t.Errorf("got %q", got)
	}
}

func TestVersionFallback(t *testing.T) {
	if got := versionLine(BuildInfo{}); !strings.HasPrefix(got, "dittybag (devel)") {
		t.Errorf("got %q", got)
	}
}

func TestFillFromBuildInfo(t *testing.T) {
	bi := &debug.BuildInfo{
		Main: debug.Module{Version: "v1.2.3"},
		Settings: []debug.BuildSetting{
			{Key: "vcs.revision", Value: "0123456789abcdef"},
			{Key: "vcs.time", Value: "2026-01-02T03:04:05Z"},
		},
	}
	got := fillFromBuildInfo(BuildInfo{}, bi)
	want := BuildInfo{Version: "v1.2.3", Commit: "0123456", Date: "2026-01-02T03:04:05Z"}
	if got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}

	// ldflags values win over build info.
	set := BuildInfo{Version: "9.9.9", Commit: "abc", Date: "d"}
	if got := fillFromBuildInfo(set, bi); got != set {
		t.Errorf("ldflags overridden: %+v", got)
	}

	// Short revisions are kept as is; nil build info changes nothing.
	short := &debug.BuildInfo{Settings: []debug.BuildSetting{{Key: "vcs.revision", Value: "abc"}}}
	if got := fillFromBuildInfo(BuildInfo{}, short); got.Commit != "abc" {
		t.Errorf("short revision: %+v", got)
	}
	if got := fillFromBuildInfo(BuildInfo{}, nil); got != (BuildInfo{}) {
		t.Errorf("nil: %+v", got)
	}
}
