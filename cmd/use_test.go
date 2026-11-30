package cmd

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/Andr0id88/dittybag/internal/apply"
	"github.com/Andr0id88/dittybag/internal/config"
	"github.com/Andr0id88/dittybag/internal/paths"
)

func runUseT(t *testing.T, d *Deps, tool, ver string, takeOver bool) (int, string, string) {
	t.Helper()
	var o, e bytes.Buffer
	code := runUse(context.Background(), d, tool, ver, takeOver, &o, &e)
	return code, o.String(), e.String()
}

// policyOf reads the saved config and describes tool's policy, or "" when
// the tool is not in it.
func policyOf(t *testing.T, d *Deps, tool string) string {
	t.Helper()
	cfg, err := config.Load(d.Paths.ConfigFile())
	if err != nil {
		t.Fatal(err)
	}
	pol, ok := cfg.CLIs[tool]
	if !ok {
		return ""
	}
	return policyText(pol)
}

func activeOf(t *testing.T, d *Deps, tool string) string {
	t.Helper()
	tl, _ := d.Catalog.Get(tool)
	act, err := d.Store.Active(tl)
	if err != nil {
		t.Fatal(err)
	}
	if act == nil {
		return ""
	}
	return act.String()
}

func TestUseSetsPolicyAndSwitches(t *testing.T) {
	cases := []struct {
		ver, policy, active, out string
	}{
		{"0.50.6", "pin 0.50.6", "0.50.6", "switched k9s 0.50.7 -> 0.50.6\n"},
		{"v0.50.6", "pin 0.50.6", "0.50.6", "switched k9s 0.50.7 -> 0.50.6\n"},
		{"0.49", "0.49.x", "0.49.2", "switched k9s 0.50.7 -> 0.49.2\n"},
		{"latest", "latest", "0.51.0", "upgraded k9s 0.50.7 -> 0.51.0\n"},
	}
	for _, c := range cases {
		t.Run(c.ver, func(t *testing.T) {
			src := &fakeSrc{versions: map[string][]string{"k9s": {"0.49.1", "0.49.2", "0.50.6", "0.50.7", "0.51.0"}}}
			d := testDeps(t, "version: 1\nclis:\n  k9s: {pin: 0.50.7}\n", src)
			install(t, d, src, "k9s", "0.50.7")
			code, out, errOut := runUseT(t, d, "k9s", c.ver, false)
			if code != 0 || out != c.out || errOut != "" {
				t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
			}
			if got := policyOf(t, d, "k9s"); got != c.policy {
				t.Errorf("policy = %q, want %q", got, c.policy)
			}
			if got := activeOf(t, d, "k9s"); got != c.active {
				t.Errorf("active = %q, want %q", got, c.active)
			}
			if s, _ := apply.ReadSummary(d.Paths); s != nil {
				t.Errorf("use wrote the sync summary: %+v", s)
			}
		})
	}
}

func TestUseAddsToolNotInConfig(t *testing.T) {
	src := &fakeSrc{versions: map[string][]string{"yq": {"4.44.1", "4.45.0"}}}
	d := testDeps(t, k9sLatest, src)
	code, out, errOut := runUseT(t, d, "yq", "4.44", false)
	if code != 0 || out != "installed yq 4.44.1\n" || errOut != "" {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	if got := policyOf(t, d, "yq"); got != "4.44.x" {
		t.Errorf("yq policy = %q", got)
	}
	if got := policyOf(t, d, "k9s"); got != "latest" {
		t.Errorf("k9s policy changed to %q", got)
	}
}

// Pending changes of other tools, krew and helm are left alone.
func TestUseTouchesOnlyTheNamedTool(t *testing.T) {
	cfgYAML := "version: 1\nclis:\n  k9s: {track: latest}\n  yq: {track: latest}\n" +
		"krew:\n  plugins: [ctx]\nhelm:\n  repos:\n    a: http://a.example\n"
	src := &fakeSrc{versions: map[string][]string{"k9s": {"0.50.7"}, "yq": {"4.45.0"}}}
	d := testDeps(t, cfgYAML, src)
	code, out, errOut := runUseT(t, d, "k9s", "latest", false)
	if code != 0 || out != "installed k9s 0.50.7\n" || errOut != "" {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	if got := activeOf(t, d, "yq"); got != "" {
		t.Errorf("yq installed by use k9s: %q", got)
	}
}

func TestUseAlreadyActive(t *testing.T) {
	src := &fakeSrc{versions: map[string][]string{"k9s": {"0.50.7"}}}
	d := testDeps(t, k9sLatest, src)
	install(t, d, src, "k9s", "0.50.7")
	code, out, errOut := runUseT(t, d, "k9s", "0.50.7", false)
	if code != 0 || out != "k9s 0.50.7 is already active\n" || errOut != "" {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	if got := policyOf(t, d, "k9s"); got != "pin 0.50.7" {
		t.Errorf("policy = %q", got)
	}
}

func TestUseRejectsBadArguments(t *testing.T) {
	cases := []struct{ tool, ver, want string }{
		{"k9s", "1.2.3.4", `"1.2.3.4"`},
		{"k9s", "banana", `"banana"`},
		{"k9s", "1", `"1"`},
		{"k9s", "0.99.0", "0.99.0"},   // no such release
		{"k9s", "0.99", "0.99"},       // no release in that minor
		{"k9", "latest", "k9s"},       // close match offered
		{"kubctl", "1.34", "kubectl"}, // close match offered
		{"zzzzzzzz", "1.0", `"zzzzzzzz"`},
	}
	for _, c := range cases {
		t.Run(c.tool+" "+c.ver, func(t *testing.T) {
			src := &fakeSrc{versions: map[string][]string{"k9s": {"0.50.7"}}}
			d := testDeps(t, k9sLatest, src)
			before, _ := os.ReadFile(d.Paths.ConfigFile())
			code, out, errOut := runUseT(t, d, c.tool, c.ver, false)
			if code != 2 || out != "" || !strings.HasPrefix(errOut, "dittybag: ") || !strings.Contains(errOut, c.want) {
				t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
			}
			if after, _ := os.ReadFile(d.Paths.ConfigFile()); !bytes.Equal(before, after) {
				t.Errorf("config changed:\n%s", after)
			}
		})
	}
}

func TestUseUnknownToolSuggestsAtMostThree(t *testing.T) {
	d := testDeps(t, k9sLatest, &fakeSrc{})
	_, _, errOut := runUseT(t, d, "kube", "latest", false)
	if !strings.Contains(errOut, "did you mean") {
		t.Fatalf("err=%q", errOut)
	}
	_, list, _ := strings.Cut(errOut, "did you mean ")
	if n := strings.Count(list, ",") + strings.Count(list, " or "); n > 2 {
		t.Errorf("more than 3 suggestions: %q", errOut)
	}
}

func TestUseConfigErrors(t *testing.T) {
	d := &Deps{Paths: paths.Paths{Config: "/c/dittybag", State: t.TempDir()}, CfgErr: fmt.Errorf("open: %w", fs.ErrNotExist)}
	code, out, errOut := runUseT(t, d, "k9s", "latest", false)
	want := "dittybag: no config at /c/dittybag/config.yaml; run dittybag first to choose your tools\n"
	if code != 2 || out != "" || errOut != want {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	d = &Deps{Paths: paths.Paths{State: t.TempDir()}, CfgErr: fmt.Errorf("clis.kubctl: unknown tool: %w", config.ErrInvalid)}
	if code, _, errOut := runUseT(t, d, "k9s", "latest", false); code != 2 || !strings.Contains(errOut, "clis.kubctl") {
		t.Fatalf("code=%d err=%q", code, errOut)
	}
	if s, _ := apply.ReadSummary(d.Paths); s != nil {
		t.Errorf("summary written: %+v", s)
	}
}

func TestUseLockHeld(t *testing.T) {
	src := &fakeSrc{versions: map[string][]string{"k9s": {"0.50.7"}}}
	d := testDeps(t, k9sLatest, src)
	unlock, err := apply.Lock(d.Paths)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	before, _ := os.ReadFile(d.Paths.ConfigFile())
	code, out, errOut := runUseT(t, d, "k9s", "0.50.7", false)
	if code != 3 || out != "" || errOut != "dittybag: another dittybag is running\n" {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	if after, _ := os.ReadFile(d.Paths.ConfigFile()); !bytes.Equal(before, after) {
		t.Errorf("config changed while locked:\n%s", after)
	}
}

func writeUnmanaged(t *testing.T, d *Deps, name string) string {
	t.Helper()
	if err := os.MkdirAll(d.Paths.Bin, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(d.Paths.Bin, name)
	if err := os.WriteFile(p, []byte("system"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestUseUnmanagedFileInTheWay(t *testing.T) {
	src := &fakeSrc{versions: map[string][]string{"k9s": {"0.50.7"}}}
	d := testDeps(t, "version: 1\n", src)
	bin := writeUnmanaged(t, d, "k9s")
	before, _ := os.ReadFile(d.Paths.ConfigFile())
	code, out, errOut := runUseT(t, d, "k9s", "latest", false)
	if code != 1 || out != "" {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	for _, w := range []string{bin, "not managed by dittybag", "dittybag takeover", "--take-over", "run dittybag"} {
		if !strings.Contains(errOut, w) {
			t.Errorf("stderr %q lacks %q", errOut, w)
		}
	}
	if b, _ := os.ReadFile(bin); string(b) != "system" {
		t.Error("unmanaged file touched")
	}
	if after, _ := os.ReadFile(d.Paths.ConfigFile()); !bytes.Equal(before, after) {
		t.Errorf("config saved despite the conflict:\n%s", after)
	}

	code, out, errOut = runUseT(t, d, "k9s", "latest", true)
	want := fmt.Sprintf("moved aside %s -> %s.pre-dittybag\ninstalled k9s 0.50.7\n", bin, bin)
	if code != 0 || out != want || errOut != "" {
		t.Fatalf("take-over: code=%d out=%q err=%q", code, out, errOut)
	}
	if b, _ := os.ReadFile(bin + ".pre-dittybag"); string(b) != "system" {
		t.Error("moved-aside copy missing")
	}
	if !d.Store.Owned(bin) {
		t.Error("k9s not activated")
	}
}

func TestUseApplyFailureKeepsSavedConfig(t *testing.T) {
	src := &fakeSrc{versions: map[string][]string{"k9s": {"0.50.6", "0.50.7"}}}
	d := testDeps(t, k9sLatest, src)
	install(t, d, src, "k9s", "0.50.7")
	src.failFetch = map[string]bool{"k9s": true}
	code, out, errOut := runUseT(t, d, "k9s", "0.50.6", false)
	if code != 1 || out != "" || !strings.Contains(errOut, "dittybag: install k9s 0.50.6: ") || !strings.Contains(errOut, "download failed") {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	if got := policyOf(t, d, "k9s"); got != "pin 0.50.6" {
		t.Errorf("policy = %q, want the saved selection", got)
	}
	if got := activeOf(t, d, "k9s"); got != "0.50.7" {
		t.Errorf("active = %q", got)
	}
}

func TestUseLookupFailureExitsOne(t *testing.T) {
	src := &fakeSrc{versErr: fmt.Errorf("github k9s: boom")}
	d := testDeps(t, k9sLatest, src)
	before, _ := os.ReadFile(d.Paths.ConfigFile())
	code, out, errOut := runUseT(t, d, "k9s", "0.50", false)
	if code != 1 || out != "" || !strings.Contains(errOut, "boom") {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	if after, _ := os.ReadFile(d.Paths.ConfigFile()); !bytes.Equal(before, after) {
		t.Errorf("config changed:\n%s", after)
	}
}

func TestCloseNames(t *testing.T) {
	d := testDeps(t, k9sLatest, &fakeSrc{})
	cases := map[string][]string{
		"k9":     {"k9s"},
		"kubctl": {"kubectl", "kubectx"},
		"helmm":  {"helm"},
		"sterm":  {"stern"},
		"zzzzzz": nil,
	}
	for in, want := range cases {
		if got := closeNames(d.Catalog, in); !slices.Equal(got, want) {
			t.Errorf("closeNames(%q) = %q, want %q", in, got, want)
		}
	}
}

// Cobra's own argument errors exit 1, so the help of use, install and
// remove must not promise exit 2 for bad arguments.
func TestQuickExitCodesText(t *testing.T) {
	env := func(string) string { return "" }
	for _, c := range []*cobra.Command{newUseCmd(env), newInstallCmd(env), newRemoveCmd(env)} {
		if strings.Contains(c.Long, "bad arguments") ||
			!strings.Contains(c.Long, "2 a bad tool or version, or the config missing or invalid") {
			t.Errorf("%s help: %q", c.Name(), c.Long)
		}
	}
}
