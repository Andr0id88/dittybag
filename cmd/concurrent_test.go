package cmd

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Andr0id88/dittybag/internal/config"
)

// rewriteConfig is another writer (the TUI, a second command, a hand edit)
// changing the config on disk after d loaded it.
func rewriteConfig(t *testing.T, d *Deps, yaml string) {
	t.Helper()
	if err := os.WriteFile(d.Paths.ConfigFile(), []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}
}

func loadSaved(t *testing.T, d *Deps) *config.Config {
	t.Helper()
	cfg, err := config.Load(d.Paths.ConfigFile())
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

// The config is read again under the lock: a change written between
// loading and locking survives use.
func TestUseKeepsAConcurrentEdit(t *testing.T) {
	src := &fakeSrc{versions: map[string][]string{"k9s": {"0.50.6", "0.50.7"}}}
	d := testDeps(t, k9sLatest, src)
	rewriteConfig(t, d, "version: 1\nclis:\n  k9s: {track: latest}\n  talosctl: {track: \"1.11\"}\n")
	code, out, errOut := runUseT(t, d, "k9s", "0.50.6", false)
	if code != 0 || errOut != "" {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	if got := policyOf(t, d, "talosctl"); got != "1.11.x" {
		t.Errorf("talosctl policy = %q, the other writer's change was lost", got)
	}
	if got := policyOf(t, d, "k9s"); got != "pin 0.50.6" {
		t.Errorf("k9s policy = %q", got)
	}
}

func TestUseConfigInvalidAfterReload(t *testing.T) {
	src := &fakeSrc{versions: map[string][]string{"k9s": {"0.50.7"}}}
	d := testDeps(t, k9sLatest, src)
	rewriteConfig(t, d, "version: 1\nclis:\n  kubctl: {track: latest}\n")
	code, _, errOut := runUseT(t, d, "k9s", "latest", false)
	if code != 2 || !strings.Contains(errOut, "kubctl") {
		t.Fatalf("code=%d err=%q", code, errOut)
	}
	rewriteConfig(t, d, "version: 1\nclis:\n  k9s: {bad: x}\n")
	if code, _, errOut = runUseT(t, d, "k9s", "latest", false); code != 2 || !strings.Contains(errOut, "clis.k9s") {
		t.Fatalf("code=%d err=%q", code, errOut)
	}
	if err := os.Remove(d.Paths.ConfigFile()); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut = runUseT(t, d, "k9s", "latest", false); code != 2 || !strings.Contains(errOut, "no config at") {
		t.Fatalf("code=%d err=%q", code, errOut)
	}
}

func TestInstallKeepsAConcurrentEdit(t *testing.T) {
	src := &fakeSrc{versions: map[string][]string{"yq": {"4.45.0"}}}
	d := testDeps(t, k9sLatest, src)
	rewriteConfig(t, d, "version: 1\nclis:\n  k9s: {pin: 0.50.6}\nkrew:\n  plugins: [ctx]\n")
	code, out, errOut := runInstallT(t, d, noWire, "yq")
	if code != 0 || out != "installed yq 4.45.0\n" || errOut != "" {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	cfg := loadSaved(t, d)
	if policyText(cfg.CLIs["k9s"]) != "pin 0.50.6" || len(cfg.Krew.Plugins) != 1 || policyText(cfg.CLIs["yq"]) != "latest" {
		t.Errorf("config = %+v", cfg)
	}
}

// A config created by someone else while install waited is used, not
// overwritten by a new one.
func TestInstallCreatesNoConfigOverAConcurrentOne(t *testing.T) {
	src := &fakeSrc{versions: map[string][]string{"k9s": {"0.50.7"}}}
	full := testDeps(t, "version: 1\nclis:\n  yq: {track: latest}\n", src)
	d := &Deps{Paths: full.Paths, CfgErr: os.ErrNotExist}
	wire := func(cfg *config.Config) (*Deps, error) { c := *full; c.Cfg = cfg; return &c, nil }
	code, out, errOut := runInstallT(t, d, wire, "k9s")
	if code != 0 || out != "installed k9s 0.50.7\n" || errOut != "" {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	if got := policyOf(t, full, "yq"); got != "latest" {
		t.Errorf("yq = %q: the config on disk was replaced", got)
	}
}

// use and install change only the named CLIs: krew, helm and binDir stay.
func TestUseAndInstallKeepOtherSections(t *testing.T) {
	src := &fakeSrc{versions: map[string][]string{"k9s": {"0.50.7"}, "yq": {"4.45.0"}}}
	for _, name := range []string{"use", "install"} {
		t.Run(name, func(t *testing.T) {
			d := testDeps(t, "", src)
			cfgYAML := "version: 1\nbinDir: " + d.Paths.Bin + "\nclis:\n  k9s: {track: latest}\n" +
				"krew:\n  plugins: [ctx, ns]\nhelm:\n  repos:\n    a: https://a.example\n  plugins:\n    diff: https://diff.example\n"
			rewriteConfig(t, d, cfgYAML)
			d.Cfg = loadSaved(t, d)
			want := loadSaved(t, d)
			var code int
			var errOut string
			if name == "use" {
				code, _, errOut = runUseT(t, d, "yq", "latest", false)
			} else {
				code, _, errOut = runInstallT(t, d, noWire, "yq")
			}
			if code != 0 || errOut != "" {
				t.Fatalf("code=%d err=%q", code, errOut)
			}
			got := loadSaved(t, d)
			delete(got.CLIs, "yq")
			if !config.Equal(got, want) {
				t.Errorf("config changed beyond yq:\n%+v\nwant\n%+v", got, want)
			}
		})
	}
}

func TestRemoveKeepsAConcurrentEdit(t *testing.T) {
	d := removeDeps(t)
	rewriteConfig(t, d, "version: 1\nclis:\n  k9s: {track: latest}\n  yq: {track: latest}\n  stern: {track: latest}\n")
	code, _, errOut := runRemoveT(t, d, true, false, "", "k9s")
	if code != 0 || errOut != "" {
		t.Fatalf("code=%d err=%q", code, errOut)
	}
	if policyOf(t, d, "stern") != "latest" || policyOf(t, d, "yq") != "latest" || policyOf(t, d, "k9s") != "" {
		t.Errorf("config = %+v", loadSaved(t, d))
	}
}

// hookReader runs fn on the first read: something changes while the user
// reads the preview.
type hookReader struct {
	fn   func()
	r    *strings.Reader
	done bool
}

func (h *hookReader) Read(p []byte) (int, error) {
	if !h.done {
		h.done = true
		h.fn()
	}
	return h.r.Read(p)
}

// remove asks before taking the lock; after yes it checks under the lock
// that what goes is still what was shown.
func TestRemovePreviewChangedAborts(t *testing.T) {
	src := &fakeSrc{}
	d := removeDeps(t)
	in := &hookReader{r: strings.NewReader("y\n"), fn: func() { install(t, d, src, "k9s", "0.51.0") }}
	var o, e bytes.Buffer
	code := runRemove(context.Background(), d, []string{"k9s"}, false, true, in, &o, &e)
	if code != 1 || !strings.Contains(e.String(), "changed") {
		t.Fatalf("code=%d out=%q err=%q", code, o.String(), e.String())
	}
	after := o.String()[strings.Index(o.String(), "[y/N] ")+len("[y/N] "):]
	if !strings.Contains(after, "k9s: version 0.51.0") {
		t.Errorf("new list not printed after the prompt: %q", o.String())
	}
	if policyOf(t, d, "k9s") == "" || activeOf(t, d, "k9s") != "0.51.0" {
		t.Error("removed although the plan changed")
	}
}

func TestRemoveAsksBeforeLocking(t *testing.T) {
	d := removeDeps(t)
	in := &hookReader{r: strings.NewReader("y\n"), fn: func() {
		// The lock is free while the question waits.
		unlock, code := lockOrExit(d, &bytes.Buffer{})
		if code != 0 {
			t.Error("lock held while asking")
			return
		}
		unlock()
	}}
	var o, e bytes.Buffer
	if code := runRemove(context.Background(), d, []string{"k9s"}, false, true, in, &o, &e); code != 0 {
		t.Fatalf("code=%d err=%q", code, e.String())
	}
}

// Files in the bin dir that dittybag does not own stay, even when they look
// like a managed version's link.
func TestRemoveLeavesUnmanagedFiles(t *testing.T) {
	d := removeDeps(t)
	var keep []string
	for _, n := range []string{"k9s-0-49-0", "k9s.pre-dittybag", "k9s-notes"} {
		p := filepath.Join(d.Paths.Bin, n)
		if err := os.WriteFile(p, []byte("mine"), 0o755); err != nil {
			t.Fatal(err)
		}
		keep = append(keep, p)
	}
	code, out, errOut := runRemoveT(t, d, true, false, "", "k9s")
	if code != 0 || errOut != "" {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	for _, p := range keep {
		if b, err := os.ReadFile(p); err != nil || string(b) != "mine" {
			t.Errorf("%s: %q %v", p, b, err)
		}
		if strings.Contains(out, p) {
			t.Errorf("%s listed for removal", p)
		}
	}
}

// Removing kubectl or helm warns when krew plugins or helm repos and
// plugins still need it and no other copy is on PATH.
func TestRemoveWarnsAboutDependents(t *testing.T) {
	cases := []struct {
		tool, cfg, warn string
	}{
		{"kubectl", "krew:\n  plugins: [ctx]\n", "krew plugins need kubectl; they will fail on apply without it"},
		{"helm", "helm:\n  repos:\n    a: https://a.example\n", "helm repos and plugins need helm; they will fail on apply without it"},
		{"helm", "helm:\n  plugins:\n    diff: https://diff.example\n", "helm repos and plugins need helm"},
	}
	for _, c := range cases {
		t.Run(c.tool+" "+strings.Fields(c.cfg)[0], func(t *testing.T) {
			src := &fakeSrc{}
			d := testDeps(t, "version: 1\nclis:\n  "+c.tool+": {track: latest}\n"+c.cfg, src)
			install(t, d, src, c.tool, "1.0.0")
			var o, e bytes.Buffer
			code := runRemove(context.Background(), d, []string{c.tool}, false, true, strings.NewReader("n\n"), &o, &e)
			if code != 0 || !strings.Contains(e.String(), c.warn) {
				t.Fatalf("code=%d out=%q err=%q", code, o.String(), e.String())
			}
		})
	}
	t.Run("another copy on PATH", func(t *testing.T) {
		src := &fakeSrc{}
		d := testDeps(t, "version: 1\nclis:\n  kubectl: {track: latest}\nkrew:\n  plugins: [ctx]\n", src)
		install(t, d, src, "kubectl", "1.0.0")
		d.SysLookPath = func(string) (string, error) { return "/usr/bin/kubectl", nil }
		var o, e bytes.Buffer
		runRemove(context.Background(), d, []string{"kubectl"}, false, true, strings.NewReader("n\n"), &o, &e)
		if strings.Contains(e.String(), "need kubectl") {
			t.Errorf("warned although another copy exists: %q", e.String())
		}
	})
	t.Run("nothing depends on it", func(t *testing.T) {
		src := &fakeSrc{}
		d := testDeps(t, "version: 1\nclis:\n  kubectl: {track: latest}\n", src)
		install(t, d, src, "kubectl", "1.0.0")
		var o, e bytes.Buffer
		runRemove(context.Background(), d, []string{"kubectl"}, false, true, strings.NewReader("n\n"), &o, &e)
		if e.String() != "" {
			t.Errorf("stderr = %q", e.String())
		}
	})
}

// A cancelled or partly failed use or install says which tools did not
// get there and that the next sync tries again.
func TestInstallReportsWhatDidNotRun(t *testing.T) {
	t.Run("cancelled", func(t *testing.T) {
		src := &fakeSrc{versions: map[string][]string{"k9s": {"0.50.7"}, "yq": {"4.45.0"}}}
		d := testDeps(t, "version: 1\n", src)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		var o, e bytes.Buffer
		code := runInstall(ctx, d, []string{"yq", "k9s"}, false, noWire, &o, &e)
		if code != 1 || !strings.Contains(e.String(), "dittybag: not run: yq, k9s\n") ||
			!strings.Contains(e.String(), "dittybag: the config keeps yq, k9s; the next sync installs them\n") {
			t.Fatalf("code=%d out=%q err=%q", code, o.String(), e.String())
		}
		if policyOf(t, d, "yq") != "latest" {
			t.Error("config rolled back")
		}
	})
	t.Run("one download failed", func(t *testing.T) {
		src := &fakeSrc{versions: map[string][]string{"k9s": {"0.50.7"}, "yq": {"4.45.0"}}, failFetch: map[string]bool{"yq": true}}
		d := testDeps(t, "version: 1\n", src)
		code, out, errOut := runInstallT(t, d, noWire, "k9s", "yq")
		if code != 1 || out != "installed k9s 0.50.7\n" || strings.Contains(errOut, "not run") ||
			!strings.HasSuffix(errOut, "dittybag: the config keeps yq; the next sync installs it\n") {
			t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
		}
	})
	t.Run("use cancelled", func(t *testing.T) {
		src := &fakeSrc{versions: map[string][]string{"k9s": {"0.50.7"}}}
		d := testDeps(t, "version: 1\n", src)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		var o, e bytes.Buffer
		code := runUse(ctx, d, "k9s", "latest", false, &o, &e)
		if code != 1 || !strings.Contains(e.String(), "dittybag: not run: k9s\n") ||
			!strings.Contains(e.String(), "the config keeps k9s; the next sync installs it") {
			t.Fatalf("code=%d out=%q err=%q", code, o.String(), e.String())
		}
	})
}

func TestRemoveConfigInvalidAfterReload(t *testing.T) {
	d := removeDeps(t)
	in := &hookReader{r: strings.NewReader("y\n"), fn: func() {
		rewriteConfig(t, d, "version: 1\nclis:\n  k9s: {track: latest}\n  kubctl: {track: latest}\n")
	}}
	var o, e bytes.Buffer
	code := runRemove(context.Background(), d, []string{"k9s"}, false, true, in, &o, &e)
	if code != 2 || !strings.Contains(e.String(), "kubctl") {
		t.Fatalf("code=%d out=%q err=%q", code, o.String(), e.String())
	}
	if activeOf(t, d, "k9s") != "0.50.7" {
		t.Error("removed although the config is invalid")
	}
}
