package paths

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestResolveDefaults(t *testing.T) {
	p, err := Resolve(env(map[string]string{"HOME": "/h"}))
	if err != nil {
		t.Fatal(err)
	}
	want := Paths{
		Home:     "/h",
		Config:   "/h/.config/dittybag",
		Data:     "/h/.local/share/dittybag",
		Cache:    "/h/.cache/dittybag",
		State:    "/h/.local/state/dittybag",
		Bin:      "/h/.local/bin",
		KrewRoot: "/h/.krew",
	}
	if p != want {
		t.Fatalf("got %+v, want %+v", p, want)
	}
	if got := p.ConfigFile(); got != "/h/.config/dittybag/config.yaml" {
		t.Errorf("ConfigFile = %q", got)
	}
	if got := p.ToolDir("kubectl", "1.34.2"); got != "/h/.local/share/dittybag/tools/kubectl/1.34.2" {
		t.Errorf("ToolDir = %q", got)
	}
}

func TestResolveXDGOverrides(t *testing.T) {
	p, err := Resolve(env(map[string]string{
		"HOME":            "/h",
		"XDG_CONFIG_HOME": "/c",
		"XDG_DATA_HOME":   "/x",
		"XDG_CACHE_HOME":  "/ca",
		"XDG_STATE_HOME":  "/s",
		"KREW_ROOT":       "/k",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if p.Config != "/c/dittybag" || p.Data != "/x/dittybag" || p.Cache != "/ca/dittybag" || p.State != "/s/dittybag" {
		t.Errorf("XDG overrides not applied: %+v", p)
	}
	if p.KrewRoot != "/k" {
		t.Errorf("KrewRoot = %q", p.KrewRoot)
	}
}

func TestResolveNoHome(t *testing.T) {
	if _, err := Resolve(env(nil)); err == nil {
		t.Fatal("expected error when HOME is empty")
	}
}

func TestTempDirUnderCache(t *testing.T) {
	p := Paths{Cache: filepath.Join(t.TempDir(), "cache")}
	d, err := p.TempDir("dl-")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(d, filepath.Join(p.Cache, "tmp")+string(filepath.Separator)) {
		t.Errorf("dir %q not under cache/tmp", d)
	}
	if st, err := os.Stat(d); err != nil || !st.IsDir() {
		t.Errorf("dir does not exist: %v", err)
	}
}

func TestWithBinExpandsTilde(t *testing.T) {
	p := Paths{Home: "/h", Bin: "/h/.local/bin"}
	if got := p.WithBin("~/bin").Bin; got != "/h/bin" {
		t.Errorf("got %q", got)
	}
	if got := p.WithBin("/opt/bin").Bin; got != "/opt/bin" {
		t.Errorf("got %q", got)
	}
	if p.Bin != "/h/.local/bin" {
		t.Error("WithBin mutated receiver")
	}
}

func TestWithBinEmptyKeepsDefaultAndBareTilde(t *testing.T) {
	p := Paths{Home: "/h", Bin: "/h/.local/bin"}
	if got := p.WithBin("").Bin; got != "/h/.local/bin" {
		t.Errorf("empty: got %q", got)
	}
	if got := p.WithBin("~").Bin; got != "/h" {
		t.Errorf("bare tilde: got %q", got)
	}
}

func TestResolveIgnoresRelativeXDG(t *testing.T) {
	p, err := Resolve(env(map[string]string{
		"HOME":            "/h",
		"XDG_CONFIG_HOME": "rel/config",
		"XDG_DATA_HOME":   "./data",
		"XDG_CACHE_HOME":  "../cache",
		"XDG_STATE_HOME":  "/s",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if p.Config != "/h/.config/dittybag" || p.Data != "/h/.local/share/dittybag" || p.Cache != "/h/.cache/dittybag" {
		t.Errorf("relative XDG values were not ignored: %+v", p)
	}
	if p.State != "/s/dittybag" {
		t.Errorf("absolute XDG_STATE_HOME lost: %q", p.State)
	}
}

func TestWithBinRelativeResolvesAgainstHome(t *testing.T) {
	p := Paths{Home: "/h", Bin: "/h/.local/bin"}
	if got := p.WithBin("bin").Bin; got != "/h/bin" {
		t.Errorf("got %q", got)
	}
	if got := p.WithBin("./tools/bin").Bin; got != "/h/tools/bin" {
		t.Errorf("got %q", got)
	}
}

// The UI preferences live beside config.yaml, never in it.
func TestUIFile(t *testing.T) {
	p, err := Resolve(env(map[string]string{"HOME": "/h", "XDG_CONFIG_HOME": "/c"}))
	if err != nil {
		t.Fatal(err)
	}
	if got := p.UIFile(); got != "/c/dittybag/ui.yaml" || got == p.ConfigFile() {
		t.Fatalf("UIFile %q", got)
	}
}
