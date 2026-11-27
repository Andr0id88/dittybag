package cmd

import (
	"bytes"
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
