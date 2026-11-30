package cmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Andr0id88/kgear/internal/apply"
	"github.com/Andr0id88/kgear/internal/config"
	"github.com/Andr0id88/kgear/internal/plan"
	"github.com/Andr0id88/kgear/internal/runner"
	"github.com/Andr0id88/kgear/internal/tui"
	"github.com/Andr0id88/kgear/internal/version"
)

func TestRootWithoutTerminal(t *testing.T) {
	old := isTerminal
	isTerminal = func() bool { return false }
	t.Cleanup(func() { isTerminal = old })
	t.Setenv("HOME", t.TempDir())

	root := newRootCmd(BuildInfo{})
	var out, errOut bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errOut)
	root.SetArgs(nil)
	err := root.Execute()
	var ee exitError
	if !errors.As(err, &ee) || ee.code != 2 {
		t.Fatalf("err = %v, want exit 2", err)
	}
	if !strings.Contains(errOut.String(), "kgear sync") || !strings.Contains(errOut.String(), "--help") {
		t.Fatalf("stderr = %q", errOut.String())
	}
	if out.Len() != 0 {
		t.Fatalf("stdout = %q", out.String())
	}
}

func TestTUIDepsObserve(t *testing.T) {
	src := &fakeSrc{versions: map[string][]string{"k9s": {"0.50.6"}}}
	d := testDeps(t, k9sLatest, src)
	install(t, d, src, "k9s", "0.50.6")
	td := tuiDeps(context.Background(), d, false, nil)
	st := td.Observe(context.Background(), td.Config)
	cs := st.CLIs["k9s"]
	if cs.Err != nil || cs.Active == nil || cs.Active.String() != "0.50.6" || len(cs.Available) != 1 {
		t.Fatalf("k9s state = %+v", cs)
	}
}

func TestTUIDepsApply(t *testing.T) {
	src := &fakeSrc{versions: map[string][]string{"k9s": {"0.50.6"}}}
	d := testDeps(t, k9sLatest, src)
	td := tuiDeps(context.Background(), d, false, nil)
	p := plan.Plan{Actions: []plan.Action{
		{Kind: plan.InstallCLI, Name: "k9s", To: "0.50.6"},
		{Kind: plan.SwitchCLI, Name: "k9s", To: "0.50.6"},
	}}
	var seen []string
	res, err := td.Apply(context.Background(), p, func(e apply.Event) {
		seen = append(seen, fmt.Sprint(e.Kind, " ", e.Step, " ", e.Action.Kind))
	})
	// Every event reaches the TUI, not only the finished actions.
	want := []string{
		fmt.Sprint(apply.Started, " 0 ", plan.InstallCLI), fmt.Sprint(apply.Finished, " 0 ", plan.InstallCLI),
		fmt.Sprint(apply.Started, " 1 ", plan.SwitchCLI), fmt.Sprint(apply.Finished, " 1 ", plan.SwitchCLI),
	}
	if err != nil || len(res.Failed) != 0 || len(res.Done) != 2 || fmt.Sprint(seen) != fmt.Sprint(want) {
		t.Fatalf("res = %+v, err = %v, events = %v", res, err, seen)
	}
	// The lock is released afterwards.
	unlock, err := apply.Lock(d.Paths)
	if err != nil {
		t.Fatalf("lock still held: %v", err)
	}
	unlock()
}

func TestTUIDepsApplyLocked(t *testing.T) {
	d := testDeps(t, k9sLatest, &fakeSrc{})
	unlock, err := apply.Lock(d.Paths)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	called := false
	_, err = tuiDeps(context.Background(), d, false, nil).Apply(context.Background(),
		plan.Plan{Actions: []plan.Action{{Kind: plan.InstallCLI, Name: "k9s", To: "0.50.6"}}},
		func(apply.Event) { called = true })
	if !errors.Is(err, apply.ErrLocked) || called {
		t.Fatalf("err = %v, progress called = %v", err, called)
	}
}

func TestTUIDepsSaveConfig(t *testing.T) {
	d := testDeps(t, k9sLatest, &fakeSrc{})
	td := tuiDeps(context.Background(), d, false, nil)
	cfg := &config.Config{Version: 1, CLIs: map[string]config.Policy{"helm": {Kind: config.TrackLatest}}}
	if err := td.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	got, err := config.Load(d.Paths.ConfigFile())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := got.CLIs["helm"]; !ok || len(got.CLIs) != 1 {
		t.Fatalf("saved config = %+v", got)
	}
}

func TestTUIDepsKrewIndexWithoutKrew(t *testing.T) {
	d := testDeps(t, k9sLatest, &fakeSrc{})
	if _, err := tuiDeps(context.Background(), d, false, nil).KrewIndex(context.Background()); err == nil {
		t.Fatal("no error without krew")
	}
}

func TestTUIDepsCarriesContext(t *testing.T) {
	type key struct{}
	ctx := context.WithValue(context.Background(), key{}, 1)
	if got := tuiDeps(ctx, testDeps(t, k9sLatest, &fakeSrc{}), false, nil).Context; got != ctx {
		t.Fatal("TUI does not get the command's context")
	}
}

func TestTUIDepsVersions(t *testing.T) {
	src := &fakeSrc{versions: map[string][]string{"talosctl": {"1.11.3", "1.12.0-beta.1"}}}
	td := tuiDeps(context.Background(), testDeps(t, k9sLatest, src), false, nil)
	vs, err := td.Versions(context.Background(), "talosctl")
	if err != nil || len(vs) != 2 || vs[0].String() != "1.12.0-beta.1" {
		t.Fatalf("versions = %v, %v", vs, err)
	}
	if _, err := td.Versions(context.Background(), "nosuchtool"); err == nil {
		t.Fatal("unknown tool gave no error")
	}
}

func TestTUIDepsObserveSystemCopy(t *testing.T) {
	d := testDeps(t, k9sLatest, &fakeSrc{versions: map[string][]string{"k9s": {"0.50.6"}}})
	d.SysLookPath = func(n string) (string, error) {
		if n == "k9s" {
			return "/usr/bin/k9s", nil
		}
		return "", errors.New("not found")
	}
	d.Runner = &runner.Fake{Results: map[string]runner.Result{"k9s version --short": {Stdout: "Version v0.50.3\n"}}}
	td := tuiDeps(context.Background(), d, false, nil)
	cs := td.Observe(context.Background(), td.Config).CLIs["k9s"]
	if cs.System == nil || cs.System.Path != "/usr/bin/k9s" || cs.System.Version == nil || cs.System.Version.String() != "0.50.3" {
		t.Fatalf("k9s state = %+v", cs)
	}
	if td.BinDir != "~/bin" {
		t.Fatalf("BinDir = %q", td.BinDir)
	}
}

func TestTildePath(t *testing.T) {
	for _, c := range [][3]string{
		{"/home/u/.local/bin", "/home/u", "~/.local/bin"},
		{"/home/u", "/home/u", "~"},
		{"/home/user2/bin", "/home/u", "/home/user2/bin"},
		{"/opt/bin", "", "/opt/bin"},
	} {
		if got := tildePath(c[0], c[1]); got != c[2] {
			t.Errorf("tildePath(%q, %q) = %q, want %q", c[0], c[1], got, c[2])
		}
	}
}

func TestTUIDepsCronStatus(t *testing.T) {
	for _, c := range []struct {
		name string
		res  runner.Result
		on   bool
		err  bool
	}{
		{"installed", runner.Result{Stdout: "0 1 * * * other\n10 11 * * 1-5 /opt/kgear sync # kgear\n"}, true, false},
		{"not installed", runner.Result{Stdout: "0 1 * * * other\n"}, false, false},
		{"no crontab yet", runner.Result{Stderr: "no crontab for u\n", Err: errors.New("exit status 1")}, false, false},
		{"failed", runner.Result{Stderr: "permission denied\n", Err: errors.New("exit status 1")}, false, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := testDeps(t, k9sLatest, &fakeSrc{})
			f := &runner.Fake{Results: map[string]runner.Result{"crontab -l": c.res}}
			d.Runner = f
			lines, err := tuiDeps(context.Background(), d, false, nil).CronStatus(context.Background())
			if (len(lines) > 0) != c.on || (err != nil) != c.err {
				t.Fatalf("lines %q err %v", lines, err)
			}
			if c.on && lines[0] != "10 11 * * 1-5 /opt/kgear sync # kgear" {
				t.Fatalf("line %q", lines[0])
			}
			if len(f.Calls) != 1 || f.Calls[0] != "crontab -l" {
				t.Fatalf("calls %v, want only crontab -l", f.Calls)
			}
		})
	}
}

func TestTUIVersion(t *testing.T) {
	if got := tuiVersion(BuildInfo{Version: "1.2.3"}); got != "1.2.3" {
		t.Fatalf("got %q", got)
	}
	old := readBuildInfo
	readBuildInfo = func() (*debug.BuildInfo, bool) { return nil, false }
	t.Cleanup(func() { readBuildInfo = old })
	if got := tuiVersion(BuildInfo{}); got != "(devel)" {
		t.Fatalf("got %q", got)
	}
}

func TestBrowserOpener(t *testing.T) {
	env := func(kv ...string) func(string) string {
		m := map[string]string{}
		for i := 0; i+1 < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return func(k string) string { return m[k] }
	}
	look := func(name string) (string, error) { return "/usr/bin/" + name, nil }
	const u = "https://helm.sh"

	// Linux with a display: xdg-open through the runner.
	f := &runner.Fake{Results: map[string]runner.Result{"xdg-open " + u: {}}}
	if err := browserOpener(f, "linux", env("WAYLAND_DISPLAY", "wayland-0"), look)(context.Background(), u); err != nil {
		t.Fatal(err)
	}
	if len(f.Calls) != 1 || f.Calls[0] != "xdg-open "+u {
		t.Fatalf("calls %v", f.Calls)
	}
	// macOS: open.
	f = &runner.Fake{Results: map[string]runner.Result{"open " + u: {}}}
	if err := browserOpener(f, "darwin", env(), look)(context.Background(), u); err != nil || len(f.Calls) != 1 {
		t.Fatalf("darwin: %v %v", err, f.Calls)
	}
	// No display (over SSH), no opener, another OS, or not a web URL:
	// an error and nothing run.
	f = &runner.Fake{}
	for name, open := range map[string]func(context.Context, string) error{
		"no display": browserOpener(f, "linux", env("SSH_CONNECTION", "x"), look),
		"no opener": browserOpener(f, "linux", env("DISPLAY", ":0"), func(string) (string, error) {
			return "", errors.New("not found")
		}),
		"windows": browserOpener(f, "windows", env(), look),
	} {
		if err := open(context.Background(), u); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if err := browserOpener(f, "linux", env("DISPLAY", ":0"), look)(context.Background(), "file:///etc/passwd"); err == nil {
		t.Error("opened a file URL")
	}
	if len(f.Calls) != 0 {
		t.Fatalf("ran %v", f.Calls)
	}
}

func TestMouseSetting(t *testing.T) {
	on, off := true, false
	for _, c := range []struct {
		flag bool
		env  string
		pref *bool
		want bool
	}{
		{false, "", nil, true},
		{true, "", nil, false},
		{false, "1", nil, false},
		{false, "0", nil, true},
		// The saved preference counts only when neither is given.
		{false, "", &off, false},
		{false, "", &on, true},
		{true, "", &on, false},
		{false, "1", &on, false},
		{false, "0", &off, true},
	} {
		if got := mouseOn(c.flag, func(string) string { return c.env }, c.pref); got != c.want {
			t.Errorf("flag %v env %q pref %v: %v", c.flag, c.env, c.pref, got)
		}
	}
	if newRootCmd(BuildInfo{}).Flags().Lookup("no-mouse") == nil {
		t.Fatal("no --no-mouse flag")
	}
}

// The TUI's Observe looks up releases for pinned tools; a failure is
// recorded beside the state, never as an error.
func TestTUIDepsObservePinned(t *testing.T) {
	src := &fakeSrc{versions: map[string][]string{"k9s": {"0.50.6", "0.50.9"}}}
	d := testDeps(t, "version: 1\nclis:\n  k9s: {pin: 0.50.6}\n", src)
	install(t, d, src, "k9s", "0.50.6")
	td := tuiDeps(context.Background(), d, false, nil)
	if cs := td.Observe(context.Background(), td.Config).CLIs["k9s"]; len(cs.Available) != 2 || cs.Err != nil {
		t.Fatalf("k9s state = %+v", cs)
	}
	src.versErr = errors.New("rate limited")
	if cs := td.Observe(context.Background(), td.Config).CLIs["k9s"]; cs.Err != nil || cs.AvailableErr == nil {
		t.Fatalf("k9s state = %+v", cs)
	}
}

// An opener that keeps running (a browser started in the foreground) does
// not hold up o: the process is started detached and o reports it opened.
func TestBrowserOpenerDoesNotWait(t *testing.T) {
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "pid")
	slow := filepath.Join(dir, "xdg-open")
	if err := os.WriteFile(slow, []byte("#!/bin/sh\necho $$ > "+pidFile+"\nexec sleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for range 50 {
			if b, err := os.ReadFile(pidFile); err == nil {
				if pid, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil {
					if p, err := os.FindProcess(pid); err == nil {
						_ = p.Kill()
					}
					return
				}
			}
			time.Sleep(20 * time.Millisecond)
		}
	})
	open := browserOpener(runner.New(), "linux", func(k string) string {
		if k == "DISPLAY" {
			return ":0"
		}
		return ""
	}, func(string) (string, error) { return slow, nil })
	start := time.Now()
	if err := open(context.Background(), "https://helm.sh"); err != nil {
		t.Fatal(err)
	}
	// The opener sleeps 30s; open waits at most the start grace of it.
	if d := time.Since(start); d > 10*time.Second {
		t.Fatalf("open waited %v", d)
	}
}

// The TUI's save writes only over the config it loaded or saved last, under
// the sync lock.
func TestTUIDepsSaveConfigGuards(t *testing.T) {
	helmOnly := &config.Config{Version: 1, CLIs: map[string]config.Policy{"helm": {Kind: config.TrackLatest}}}
	t.Run("unchanged on disk", func(t *testing.T) {
		d := testDeps(t, k9sLatest, &fakeSrc{})
		td := tuiDeps(context.Background(), d, false, nil)
		if err := td.SaveConfig(helmOnly); err != nil {
			t.Fatal(err)
		}
		// Its own save is the new baseline.
		if err := td.SaveConfig(d.Cfg); err != nil {
			t.Fatalf("second save: %v", err)
		}
	})
	t.Run("changed on disk", func(t *testing.T) {
		d := testDeps(t, k9sLatest, &fakeSrc{})
		td := tuiDeps(context.Background(), d, false, nil)
		other := "version: 1\nclis:\n  talosctl: {track: \"1.11\"}\n"
		rewriteConfig(t, d, other)
		if err := td.SaveConfig(helmOnly); !errors.Is(err, tui.ErrConfigChanged) {
			t.Fatalf("err = %v", err)
		}
		if b, _ := os.ReadFile(d.Paths.ConfigFile()); string(b) != other {
			t.Fatalf("config written:\n%s", b)
		}
		cfg, changed, err := td.LoadConfig()
		if err != nil || !changed || policyText(cfg.CLIs["talosctl"]) != "1.11.x" {
			t.Fatalf("LoadConfig = %+v %v %v", cfg, changed, err)
		}
		td.AdoptConfig(cfg)
		if _, changed, _ := td.LoadConfig(); changed {
			t.Fatal("still changed after adopting")
		}
		if err := td.SaveConfig(helmOnly); err != nil {
			t.Fatalf("save after adopting: %v", err)
		}
	})
	t.Run("same content rewritten", func(t *testing.T) {
		d := testDeps(t, k9sLatest, &fakeSrc{})
		td := tuiDeps(context.Background(), d, false, nil)
		rewriteConfig(t, d, "# a comment\nversion: 1\nclis:\n  k9s:   {track: latest}\n")
		if _, changed, _ := td.LoadConfig(); changed {
			t.Fatal("same config reported as changed")
		}
		if err := td.SaveConfig(helmOnly); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("lock held", func(t *testing.T) {
		d := testDeps(t, k9sLatest, &fakeSrc{})
		td := tuiDeps(context.Background(), d, false, nil)
		unlock, err := apply.Lock(d.Paths)
		if err != nil {
			t.Fatal(err)
		}
		defer unlock()
		if err := td.SaveConfig(helmOnly); !errors.Is(err, apply.ErrLocked) {
			t.Fatalf("err = %v", err)
		}
		if policyOf(t, d, "helm") != "" {
			t.Fatal("written while locked")
		}
	})
	t.Run("first run", func(t *testing.T) {
		d := testDeps(t, k9sLatest, &fakeSrc{})
		if err := os.Remove(d.Paths.ConfigFile()); err != nil {
			t.Fatal(err)
		}
		td := tuiDeps(context.Background(), d, true, nil)
		if _, changed, _ := td.LoadConfig(); changed {
			t.Fatal("missing config reported as changed on a first run")
		}
		rewriteConfig(t, d, k9sLatest) // another kgear created one meanwhile
		if err := td.SaveConfig(helmOnly); !errors.Is(err, tui.ErrConfigChanged) {
			t.Fatalf("err = %v", err)
		}
		if err := os.Remove(d.Paths.ConfigFile()); err != nil {
			t.Fatal(err)
		}
		if err := td.SaveConfig(helmOnly); err != nil {
			t.Fatalf("first save: %v", err)
		}
	})
	t.Run("invalid on disk", func(t *testing.T) {
		d := testDeps(t, k9sLatest, &fakeSrc{})
		td := tuiDeps(context.Background(), d, false, nil)
		rewriteConfig(t, d, "version: 1\nclis:\n  k9s: {bad: x}\n")
		if err := td.SaveConfig(helmOnly); !errors.Is(err, tui.ErrConfigChanged) {
			t.Fatalf("err = %v", err)
		}
		if _, _, err := td.LoadConfig(); err == nil {
			t.Fatal("LoadConfig read an invalid config")
		}
	})
}

// An opener that fails at once counts as not opened: the TUI then shows
// and copies the URL.
func TestBrowserOpenerEarlyFailure(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, "xdg-open")
	if err := os.WriteFile(bad, []byte("#!/bin/sh\nexit 4\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	open := browserOpener(runner.New(), "linux", func(k string) string {
		if k == "DISPLAY" {
			return ":0"
		}
		return ""
	}, func(string) (string, error) { return bad, nil })
	if err := open(context.Background(), "https://helm.sh"); err == nil {
		t.Fatal("a failed opener counted as opened")
	}
}

// The theme comes from the flag, KGEAR_THEME, ui.yaml or the default;
// NO_COLOR forces mono. A broken ui.yaml is a notice, never fatal.
func TestUISettings(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "ui.yaml")
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	if err := os.WriteFile(path, []byte("theme: terminal\nmouse: false\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		flag  string
		env   map[string]string
		theme string
	}{
		{"", nil, "terminal"},
		{"mono", nil, "mono"},
		{"", map[string]string{"KGEAR_THEME": "kgear"}, "kgear"},
		{"terminal", map[string]string{"KGEAR_THEME": "mono"}, "terminal"},
		{"kgear", map[string]string{"NO_COLOR": "1"}, "mono"},
	} {
		ui, err := uiSettings(path, c.flag, false, env(c.env))
		if err != nil || ui.theme != c.theme || ui.mouse || ui.notice != "" {
			t.Errorf("flag %q env %v: %+v %v, want %s", c.flag, c.env, ui, err, c.theme)
		}
		if ui.noColor != (c.env["NO_COLOR"] != "") {
			t.Errorf("noColor %v", ui.noColor)
		}
	}
	if _, err := uiSettings(path, "neon", false, env(nil)); err == nil {
		t.Fatal("unknown --theme accepted")
	}
	if _, err := uiSettings(path, "", false, env(map[string]string{"KGEAR_THEME": "neon"})); err == nil {
		t.Fatal("unknown KGEAR_THEME accepted")
	}
	// No file: the defaults.
	ui, err := uiSettings(filepath.Join(dir, "none.yaml"), "", false, env(nil))
	if err != nil || ui.theme != tui.ThemeKgear || !ui.mouse || ui.notice != "" {
		t.Fatalf("no file: %+v %v", ui, err)
	}
	// A broken file is ignored with a notice.
	if err := os.WriteFile(path, []byte("theme: ["), 0o644); err != nil {
		t.Fatal(err)
	}
	ui, err = uiSettings(path, "", false, env(nil))
	if err != nil || ui.theme != tui.ThemeKgear || !ui.mouse || !strings.Contains(ui.notice, "ui.yaml") {
		t.Fatalf("broken file: %+v %v", ui, err)
	}
	// An unknown saved theme too.
	if err := os.WriteFile(path, []byte("theme: neon\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if ui, err = uiSettings(path, "", false, env(nil)); err != nil || ui.theme != tui.ThemeKgear || !strings.Contains(ui.notice, "neon") {
		t.Fatalf("unknown saved theme: %+v %v", ui, err)
	}
	// The default theme's name before the rename to kgear is unknown now:
	// a saved one falls back to the default with a one-line notice and keeps
	// the other preferences, while the flag and the env var reject it.
	oldDefault := "ditty" + "bag"
	if err := os.WriteFile(path, []byte("theme: "+oldDefault+"\nmouse: false\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ui, err = uiSettings(path, "", false, env(nil))
	if err != nil || ui.theme != tui.ThemeKgear || ui.mouse || !strings.Contains(ui.notice, oldDefault) || strings.Contains(ui.notice, "\n") {
		t.Fatalf("old default theme in ui.yaml: %+v %v", ui, err)
	}
	if _, err := uiSettings(path, oldDefault, false, env(nil)); err == nil {
		t.Fatal("old default name accepted as --theme")
	}
	if _, err := uiSettings(path, "", false, env(map[string]string{"KGEAR_THEME": oldDefault})); err == nil {
		t.Fatal("old default name accepted as KGEAR_THEME")
	}
	if newRootCmd(BuildInfo{}).Flags().Lookup("theme") == nil {
		t.Fatal("no --theme flag")
	}
}

// T saves only the theme: the mouse preference and unknown keys stay, and
// a broken file is left alone.
func TestSaveTheme(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cfg", "ui.yaml")
	if err := saveTheme(path)("mono"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("theme: mono\nmouse: false\nlater: 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := saveTheme(path)("terminal"); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	for _, want := range []string{"theme: terminal", "mouse: false", "later: 1"} {
		if !strings.Contains(string(data), want) {
			t.Fatalf("missing %q:\n%s", want, data)
		}
	}
	if err := os.WriteFile(path, []byte("theme: ["), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := saveTheme(path)("kgear"); err == nil {
		t.Fatal("a broken ui.yaml was overwritten")
	}
	if data, _ := os.ReadFile(path); string(data) != "theme: [" {
		t.Fatalf("broken file changed: %q", data)
	}
	// config.yaml beside it is never touched.
	cfg := filepath.Join(filepath.Dir(path), "config.yaml")
	body := []byte("version: 1\nclis:\n  kubectl: {track: latest}\n")
	if err := os.WriteFile(cfg, body, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("theme: mono\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := saveTheme(path)("terminal"); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(cfg); !bytes.Equal(got, body) {
		t.Fatalf("config.yaml changed:\n%s", got)
	}
	if got, _ := os.ReadFile(path); !strings.Contains(string(got), "theme: terminal") {
		t.Fatalf("ui.yaml: %s", got)
	}
}

// The welcome belongs to a first run only: once a first-run session saved
// its config, the next start reads it and shows no welcome.
func TestFirstRunOnlyWithoutConfig(t *testing.T) {
	d := testDeps(t, k9sLatest, &fakeSrc{})
	if err := os.Remove(d.Paths.ConfigFile()); err != nil {
		t.Fatal(err)
	}
	getenv := func(string) string { return "" }
	welcome := func(td tui.Deps) bool {
		return strings.Contains(tui.New(td).View().Content, "press any key to continue")
	}
	_, err := loadConfig(d.Paths, d.Catalog)
	first, err := isFirstRun(err)
	if err != nil || !first {
		t.Fatalf("no config: first run %v, err %v", first, err)
	}
	td := tuiDepsEnv(context.Background(), d, first, nil, getenv)
	if !welcome(td) {
		t.Fatal("first run without the welcome")
	}
	if err := td.SaveConfig(d.Cfg); err != nil { // w, or the save before an apply
		t.Fatal(err)
	}
	cfg, err := loadConfig(d.Paths, d.Catalog)
	if first, err = isFirstRun(err); err != nil || first {
		t.Fatalf("after the save: first run %v, err %v", first, err)
	}
	if welcome(tuiDepsEnv(context.Background(), d.withConfig(cfg), first, nil, getenv)) {
		t.Fatal("welcome on the start after a save")
	}
	// A config that is broken is an error, not a first run.
	rewriteConfig(t, d, "version: 1\nclis: [\n")
	_, err = loadConfig(d.Paths, d.Catalog)
	if first, err = isFirstRun(err); err == nil || first {
		t.Fatalf("broken config: first run %v, err %v", first, err)
	}
}

// Released reads the release dates the GitHub cache holds; nothing is
// fetched.
func TestTUIDepsReleased(t *testing.T) {
	d := testDeps(t, k9sLatest, &fakeSrc{})
	dir := filepath.Join(d.Paths.Cache, "releases")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	cat, _ := d.Catalog.Get("k9s")
	body := `{"schema":2,"etag":"\"e\"","releases":[{"Tag":"v0.50.6","PublishedAt":"2026-11-25T10:00:00Z"}]}`
	if err := os.WriteFile(filepath.Join(dir, strings.ReplaceAll(cat.Repo, "/", "_")+".json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	td := tuiDeps(context.Background(), d, false, nil)
	got := td.Released("k9s")
	if at := got[version.V{Major: 0, Minor: 50, Patch: 6}]; !at.Equal(time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)) {
		t.Fatalf("dates %v", got)
	}
	if td.Released("nosuchtool") != nil {
		t.Fatal("dates for an unknown tool")
	}
}
