package doctor

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Andr0id88/kgear/internal/apply"
	"github.com/Andr0id88/kgear/internal/catalog"
	"github.com/Andr0id88/kgear/internal/config"
	"github.com/Andr0id88/kgear/internal/cron"
	"github.com/Andr0id88/kgear/internal/paths"
	"github.com/Andr0id88/kgear/internal/runner"
	"github.com/Andr0id88/kgear/internal/store"
)

var now = time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)

type env struct {
	t    *testing.T
	home string
	vars map[string]string
	d    Deps
	fake *runner.Fake
}

func newEnv(t *testing.T, tools ...string) *env {
	t.Helper()
	h := t.TempDir()
	p := paths.Paths{
		Home: h, Config: filepath.Join(h, "cfg"), Data: filepath.Join(h, "data"),
		Cache: filepath.Join(h, "cache"), State: filepath.Join(h, "state"),
		Bin: filepath.Join(h, "bin"), KrewRoot: filepath.Join(h, "krew"),
	}
	for _, d := range []string{p.Bin, filepath.Join(p.KrewRoot, "bin")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cat, err := catalog.Load()
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Version: 1, CLIs: map[string]config.Policy{}}
	for _, n := range tools {
		cfg.CLIs[n] = config.Policy{Kind: config.TrackLatest}
	}
	e := &env{t: t, home: h, fake: &runner.Fake{Results: map[string]runner.Result{}}}
	e.vars = map[string]string{
		"SHELL": "/bin/zsh",
		"PATH":  p.Bin + ":" + filepath.Join(p.KrewRoot, "bin") + ":/usr/bin",
	}
	e.d = Deps{
		P: p, Getenv: func(k string) string { return e.vars[k] },
		Store: store.Store{P: p}, Catalog: cat, Config: cfg, R: e.fake,
		Cron:    func() (string, error) { return "", nil },
		Summary: func() (*apply.Summary, error) { return &apply.Summary{At: now}, nil },
		Now:     func() time.Time { return now },
		// An empty system: no /etc/passwd entry, no packaged completions.
		SystemRoot: filepath.Join(h, "root"), GOOS: "linux",
	}
	return e
}

func (e *env) check(name string) Check {
	e.t.Helper()
	for _, c := range Run(context.Background(), e.d) {
		if c.Name == name {
			return c
		}
	}
	e.t.Fatalf("no check %q", name)
	return Check{}
}

func (e *env) has(name string) bool {
	for _, c := range Run(context.Background(), e.d) {
		if c.Name == name {
			return true
		}
	}
	return false
}

func (e *env) write(path, content string, mode os.FileMode) {
	e.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		e.t.Fatal(err)
	}
}

func want(t *testing.T, c Check, s Status) {
	t.Helper()
	if c.Status != s {
		t.Fatalf("%s: status %s (%s / fix %q), want %s", c.Name, c.Status, c.Detail, c.Fix, s)
	}
}

func TestPathBinOK(t *testing.T) {
	want(t, newEnv(t).check("path-bin"), OK)
}

func TestPathBinMissingFailsWithExport(t *testing.T) {
	e := newEnv(t)
	e.vars["PATH"] = "/usr/bin"
	c := e.check("path-bin")
	want(t, c, FAIL)
	if !strings.Contains(c.Fix, `export PATH="$HOME/bin:$PATH"`) || !strings.Contains(c.Fix, "~/.zshrc") {
		t.Fatalf("fix %q", c.Fix)
	}
	e.vars["SHELL"] = "/usr/bin/bash"
	if f := e.check("path-bin").Fix; !strings.Contains(f, "~/.bashrc") {
		t.Fatalf("bash fix %q", f)
	}
	e.vars["SHELL"] = "/usr/bin/fish"
	if f := e.check("path-bin").Fix; !strings.Contains(f, "~/.profile") {
		t.Fatalf("other fix %q", f)
	}
}

func TestPathKrewMissingFails(t *testing.T) {
	e := newEnv(t)
	e.write(filepath.Join(e.d.P.KrewRoot, "bin", "kubectl-krew"), "x", 0o755)
	want(t, e.check("path-krew"), OK)
	e.vars["PATH"] = e.d.P.Bin
	want(t, e.check("path-krew"), FAIL)
}

func TestPathKrewMissingFailsWhenPluginsConfigured(t *testing.T) {
	e := newEnv(t)
	e.d.Config.Krew.Plugins = []string{"ctx"}
	e.vars["PATH"] = e.d.P.Bin
	want(t, e.check("path-krew"), FAIL)
}

func TestPathKrewSkippedWhenKrewNotUsed(t *testing.T) {
	e := newEnv(t)
	e.vars["PATH"] = e.d.P.Bin
	c := e.check("path-krew")
	want(t, c, OK)
	if c.Detail != "krew not used" {
		t.Fatalf("detail %q", c.Detail)
	}
}

func TestShadowedBinaryWarns(t *testing.T) {
	e := newEnv(t, "kubectl")
	other := filepath.Join(e.home, "usr", "bin")
	e.write(filepath.Join(other, "kubectl"), "#!/bin/sh\n", 0o755)
	managed := filepath.Join(e.d.P.Data, "tools", "kubectl", "1.34.2", "kubectl")
	e.write(managed, "#!/bin/sh\n", 0o755)
	if err := os.Symlink(managed, filepath.Join(e.d.P.Bin, "kubectl")); err != nil {
		t.Fatal(err)
	}
	e.vars["PATH"] = other + ":" + e.d.P.Bin
	c := e.check("shadowed")
	want(t, c, WARN)
	if !strings.Contains(c.Detail, filepath.Join(other, "kubectl")) {
		t.Fatalf("detail %q", c.Detail)
	}
	if c.Fix != "run kgear takeover" {
		t.Fatalf("fix %q", c.Fix)
	}
	e.vars["PATH"] = e.d.P.Bin + ":" + other
	want(t, e.check("shadowed"), OK)
}

func TestOldVersionedWarns(t *testing.T) {
	e := newEnv(t, "talosctl")
	usr := filepath.Join(e.home, "usr")
	old := filepath.Join(usr, "talosctl-1-11-3")
	e.write(old, "x", 0o755)
	e.write(filepath.Join(usr, "talosctl-other"), "x", 0o755)
	e.vars["PATH"] += ":" + usr
	c := e.check("old-versioned")
	want(t, c, WARN)
	if c.Fix != "rm "+old {
		t.Fatalf("fix %q", c.Fix)
	}
}

func TestOldVersionedSudoOnlyOutsideHome(t *testing.T) {
	e := newEnv(t, "talosctl")
	outside := t.TempDir() // not under e.home
	sys := filepath.Join(outside, "talosctl-1-10-0")
	e.write(sys, "x", 0o755)
	mine := filepath.Join(e.home, "usr", "talosctl-1-11-3")
	e.write(mine, "x", 0o755)
	e.vars["PATH"] += ":" + filepath.Join(e.home, "usr") + ":" + outside
	c := e.check("old-versioned")
	want(t, c, WARN)
	if want := "rm " + mine + "; sudo rm " + sys; c.Fix != want {
		t.Fatalf("fix %q, want %q", c.Fix, want)
	}
}

func TestOldVersionedIgnoresOwned(t *testing.T) {
	e := newEnv(t, "talosctl")
	target := filepath.Join(e.d.P.Data, "tools", "talosctl", "1.11.3", "talosctl")
	e.write(target, "x", 0o755)
	if err := os.Symlink(target, filepath.Join(e.d.P.Bin, "talosctl-1-11-3")); err != nil {
		t.Fatal(err)
	}
	want(t, e.check("old-versioned"), OK)
}

func TestCompletionsZshWarns(t *testing.T) {
	e := newEnv(t, "kubectl", "kubectx")
	e.write(filepath.Join(e.home, ".zshrc"), "alias k=kubectl\n", 0o644)
	c := e.check("completions")
	want(t, c, WARN)
	if !strings.Contains(c.Fix, "source <(kubectl completion zsh)") || strings.Contains(c.Fix, "kubectx") {
		t.Fatalf("fix %q", c.Fix)
	}
	e.write(filepath.Join(e.home, ".zshrc"), "source <(kubectl completion zsh)\n", 0o644)
	want(t, e.check("completions"), OK)
}

func TestCompletionsZdotdirAndBash(t *testing.T) {
	e := newEnv(t, "kubectl")
	zd := filepath.Join(e.home, "zd")
	e.vars["ZDOTDIR"] = zd
	e.write(filepath.Join(zd, ".zshrc"), "compdef _kubectl kubectl\n", 0o644)
	want(t, e.check("completions"), OK)
	e.vars["SHELL"] = "/bin/bash"
	e.write(filepath.Join(e.home, ".bashrc"), "source <(kubectl completion bash)\n", 0o644)
	want(t, e.check("completions"), OK)
	e.vars["SHELL"] = "/usr/bin/fish"
	if e.has("completions") {
		t.Fatal("fish must skip the check")
	}
}

func TestCronMissingWarns(t *testing.T) {
	e := newEnv(t)
	c := e.check("cron")
	want(t, c, WARN)
	if c.Fix != "run kgear cron install" {
		t.Fatalf("fix %q", c.Fix)
	}
}

func TestCronBinaryMissingFails(t *testing.T) {
	e := newEnv(t)
	e.d.Cron = func() (string, error) { return "17 */6 * * * /nonexistent/kgear sync # kgear", nil }
	want(t, e.check("cron"), FAIL)
}

func TestCronOK(t *testing.T) {
	e := newEnv(t)
	bin := filepath.Join(e.home, "kgear")
	e.write(bin, "x", 0o755)
	e.d.Cron = func() (string, error) { return "17 */6 * * * " + bin + " sync # kgear", nil }
	want(t, e.check("cron"), OK)
}

func TestCronQuotedPathWithSpace(t *testing.T) {
	e := newEnv(t)
	bin := filepath.Join(e.home, "my tools", "kgear")
	e.write(bin, "x", 0o755)
	e.d.Cron = func() (string, error) { return cron.Line(bin), nil }
	c := e.check("cron")
	want(t, c, OK)
	if c.Detail != "crontab runs "+bin {
		t.Fatalf("detail %q", c.Detail)
	}
	e.d.Cron = func() (string, error) { return `17 */6 * * * "` + bin + `" sync # kgear`, nil }
	want(t, e.check("cron"), OK)
	odd := filepath.Join(e.home, "it's 50%", "kgear")
	e.write(odd, "x", 0o755)
	e.d.Cron = func() (string, error) { return cron.Line(odd), nil }
	if c := e.check("cron"); c.Status != OK || c.Detail != "crontab runs "+odd {
		t.Fatalf("%+v", c)
	}
	e.d.Cron = func() (string, error) { return `17 */6 * * * '` + bin + `x' sync # kgear`, nil }
	want(t, e.check("cron"), FAIL)
	e.d.Cron = func() (string, error) { return `17 */6 * * * '` + bin + ` sync # kgear`, nil }
	want(t, e.check("cron"), FAIL)
}

func TestCronUnavailableAndError(t *testing.T) {
	e := newEnv(t)
	e.d.Cron = func() (string, error) {
		return "", &exec.Error{Name: "crontab", Err: exec.ErrNotFound}
	}
	want(t, e.check("cron"), WARN)
	e.d.Cron = func() (string, error) { return "", errors.New("boom") }
	want(t, e.check("cron"), UNREACHABLE)
}

func TestLastSync(t *testing.T) {
	e := newEnv(t)
	want(t, e.check("last-sync"), OK)
	e.d.Summary = func() (*apply.Summary, error) { return nil, nil }
	want(t, e.check("last-sync"), WARN)
	e.d.Summary = func() (*apply.Summary, error) { return &apply.Summary{At: now.Add(-8 * 24 * time.Hour)}, nil }
	want(t, e.check("last-sync"), WARN)
	e.d.Summary = func() (*apply.Summary, error) {
		return &apply.Summary{At: now, Failures: 1, Errors: []string{"install k9s: boom"}}, nil
	}
	c := e.check("last-sync")
	want(t, c, WARN)
	if !strings.Contains(c.Detail, "install k9s: boom") {
		t.Fatalf("detail %q", c.Detail)
	}
	e.d.Summary = func() (*apply.Summary, error) { return nil, errors.New("corrupt") }
	want(t, e.check("last-sync"), UNREACHABLE)
}

func TestUnmanagedWarns(t *testing.T) {
	e := newEnv(t, "kubectl")
	e.write(filepath.Join(e.d.P.Bin, "kubectl"), "x", 0o755)
	c := e.check("unmanaged")
	want(t, c, WARN)
	if !strings.Contains(c.Detail, filepath.Join(e.d.P.Bin, "kubectl")) {
		t.Fatalf("detail %q", c.Detail)
	}
}

const kubeJSON = `{"clientVersion":{"gitVersion":"v1.34.2"},"serverVersion":{"gitVersion":"v1.%d.1+k3s1"}}`
const kubeKey = "kubectl version -o json --request-timeout=5s"

func kubeEnv(t *testing.T) *env {
	e := newEnv(t, "kubectl")
	e.d.Kubectl = filepath.Join(e.d.P.Bin, "kubectl")
	return e
}

func TestKubeSkew(t *testing.T) {
	e := kubeEnv(t)
	e.fake.Results[kubeKey] = runner.Result{Stdout: strings.Replace(kubeJSON, "%d", "33", 1)}
	want(t, e.check("kube-skew"), OK)
	e.fake.Results[kubeKey] = runner.Result{Stdout: strings.Replace(kubeJSON, "%d", "31", 1)}
	c := e.check("kube-skew")
	want(t, c, WARN)
	if !strings.Contains(c.Fix, "1.31") {
		t.Fatalf("fix %q", c.Fix)
	}
}

func TestKubeSkewUnreachableNeverOK(t *testing.T) {
	e := kubeEnv(t)
	e.fake.Results[kubeKey] = runner.Result{Err: errors.New("kubectl: i/o timeout")}
	want(t, e.check("kube-skew"), UNREACHABLE)
	e.fake.Results[kubeKey] = runner.Result{Stdout: "not json"}
	want(t, e.check("kube-skew"), UNREACHABLE)
}

func TestKubeSkewNoContext(t *testing.T) {
	e := kubeEnv(t)
	e.fake.Results[kubeKey] = runner.Result{
		Stderr: "error: current-context is not set", Err: errors.New("kubectl: exit status 1: error: current-context is not set"),
	}
	c := e.check("kube-skew")
	want(t, c, WARN)
	if c.Detail != "no current context" {
		t.Fatalf("detail %q", c.Detail)
	}
	e.fake.Results[kubeKey] = runner.Result{Stdout: `{"clientVersion":{"gitVersion":"v1.34.2"}}`}
	want(t, e.check("kube-skew"), WARN)
}

func TestKubeSkewOmittedWithoutKubectl(t *testing.T) {
	e := newEnv(t)
	if e.has("kube-skew") {
		t.Fatal("must be omitted")
	}
}

const talosKey = "talosctl version"
const talosOut = "Client:\n\tTag:         v1.11.3\n\tSHA:         abc\nServer:\n\tNODE:        10.0.0.1\n\tTag:         v1.%d.0\n"

func talosEnv(t *testing.T) *env {
	e := newEnv(t, "talosctl")
	e.d.Talosctl = filepath.Join(e.d.P.Bin, "talosctl")
	e.vars["TALOSCONFIG"] = filepath.Join(e.home, "tc")
	e.write(e.vars["TALOSCONFIG"], "x", 0o600)
	return e
}

func TestTalosSkew(t *testing.T) {
	e := talosEnv(t)
	e.fake.Results[talosKey] = runner.Result{Stdout: strings.Replace(talosOut, "%d", "11", 1)}
	want(t, e.check("talos-skew"), OK)
	e.fake.Results[talosKey] = runner.Result{Stdout: strings.Replace(talosOut, "%d", "12", 1)}
	want(t, e.check("talos-skew"), WARN)
}

func TestTalosSkewUnreachableAndSkips(t *testing.T) {
	e := talosEnv(t)
	e.fake.Results[talosKey] = runner.Result{Err: errors.New("talosctl: deadline")}
	want(t, e.check("talos-skew"), UNREACHABLE)
	e.fake.Results[talosKey] = runner.Result{Stdout: "Client:\n\tTag: v1.11.3\n"}
	want(t, e.check("talos-skew"), UNREACHABLE)
	delete(e.vars, "TALOSCONFIG")
	if e.has("talos-skew") {
		t.Fatal("no talosconfig must skip")
	}
	e2 := newEnv(t, "kubectl")
	e2.d.Talosctl = "talosctl"
	if e2.has("talos-skew") {
		t.Fatal("unconfigured must skip")
	}
}

func TestChecksAreIndependent(t *testing.T) {
	e := newEnv(t)
	e.d.Summary = func() (*apply.Summary, error) { panic("boom") }
	got := Run(context.Background(), e.d)
	var ls, pb Check
	for _, c := range got {
		switch c.Name {
		case "last-sync":
			ls = c
		case "path-bin":
			pb = c
		}
	}
	want(t, ls, UNREACHABLE)
	want(t, pb, OK)
}

func TestOldVersionedUnreadableDirIsUnreachable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read everything")
	}
	e := newEnv(t, "talosctl")
	dir := filepath.Join(e.home, "locked")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(dir, 0o755); err != nil {
			t.Error(err)
		}
	})
	e.vars["PATH"] += ":" + dir
	want(t, e.check("old-versioned"), UNREACHABLE)
}

func TestConfigMissingStillRunsOthers(t *testing.T) {
	e := newEnv(t)
	e.d.Config = nil
	e.d.ConfigErr = fmt.Errorf("load: %w", fs.ErrNotExist)
	c := e.check("config")
	want(t, c, FAIL)
	if c.Fix != "run kgear to choose your tools" {
		t.Fatalf("fix %q", c.Fix)
	}
	want(t, e.check("path-bin"), OK)
	want(t, e.check("last-sync"), OK)
	for _, n := range []string{"shadowed", "old-versioned", "completions", "unmanaged", "talos-skew"} {
		if e.has(n) {
			t.Fatalf("%s needs the config and must be skipped", n)
		}
	}
}

func TestConfigInvalidFails(t *testing.T) {
	e := newEnv(t)
	e.d.Config = nil
	e.d.ConfigErr = errors.New("config.yaml:3: bad policy")
	c := e.check("config")
	want(t, c, FAIL)
	if !strings.Contains(c.Detail, "bad policy") || strings.Contains(c.Fix, "choose your tools") {
		t.Fatalf("%+v", c)
	}
	want(t, e.check("path-krew"), OK)
}

// Local leaves out the cluster checks, so nothing asks a cluster; Cluster
// runs only them. The default (All) is what `kgear doctor` runs.
func TestScopeSplitsClusterChecks(t *testing.T) {
	e := kubeEnv(t)
	e.fake.Results[kubeKey] = runner.Result{Stdout: strings.Replace(kubeJSON, "%d", "33", 1)}
	names := func(cs []Check) []string {
		var out []string
		for _, c := range cs {
			out = append(out, c.Name)
		}
		return out
	}
	e.d.Scope = Local
	local := Run(context.Background(), e.d)
	for _, c := range local {
		if c.Name == "kube-skew" || c.Name == "talos-skew" {
			t.Fatalf("local run has %s", c.Name)
		}
	}
	if len(e.fake.Calls) != 0 {
		t.Fatalf("local run ran %v", e.fake.Calls)
	}
	e.d.Scope = Cluster
	if got := names(Run(context.Background(), e.d)); strings.Join(got, ",") != "kube-skew" {
		t.Fatalf("cluster run %v", got)
	}
	e.d.Scope = All
	all := names(Run(context.Background(), e.d))
	if len(all) != len(local)+1 || all[len(all)-1] != "kube-skew" {
		t.Fatalf("all %v, local %v", all, names(local))
	}
}
