package cmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Andr0id88/kgear/internal/apply"
	"github.com/Andr0id88/kgear/internal/catalog"
	"github.com/Andr0id88/kgear/internal/config"
	"github.com/Andr0id88/kgear/internal/github"
	"github.com/Andr0id88/kgear/internal/helm"
	"github.com/Andr0id88/kgear/internal/krew"
	"github.com/Andr0id88/kgear/internal/paths"
	"github.com/Andr0id88/kgear/internal/plan"
	"github.com/Andr0id88/kgear/internal/runner"
	"github.com/Andr0id88/kgear/internal/store"
	"github.com/Andr0id88/kgear/internal/version"
)

type fakeSrc struct {
	versions  map[string][]string
	versErr   error
	failFetch map[string]bool
	delay     map[string]time.Duration

	// together, when set, holds each download until that many are in
	// flight; one still waiting after 10s records gateMissed.
	together   int
	allIn      chan struct{}
	gateMissed bool

	// released dates releases (tool -> version -> date); with any set the
	// source answers VersionsDated, as the GitHub source does.
	released map[string]map[string]time.Time

	mu        sync.Mutex
	inFlight  int
	maxFlight int
}

func (f *fakeSrc) VersionsDated(ctx context.Context, t catalog.Tool) ([]version.V, map[version.V]time.Time, error) {
	vs, err := f.Versions(ctx, t)
	dates := map[version.V]time.Time{}
	for s, at := range f.released[t.Name] {
		v, perr := version.Parse(s)
		if perr != nil {
			return nil, nil, perr
		}
		dates[v] = at
	}
	return vs, dates, err
}

func (f *fakeSrc) Versions(_ context.Context, t catalog.Tool) ([]version.V, error) {
	if f.versErr != nil {
		return nil, f.versErr
	}
	var out []version.V
	for _, s := range f.versions[t.Name] {
		v, err := version.Parse(s)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	version.Sort(out)
	return out, nil
}

func (f *fakeSrc) Fetch(_ context.Context, t catalog.Tool, _ version.V, _ catalog.Target, dest string, _ func(done, total int64)) error {
	f.mu.Lock()
	f.inFlight++
	f.maxFlight = max(f.maxFlight, f.inFlight)
	if f.together > 0 && f.inFlight == f.together {
		close(f.allIn)
		f.together = -1
	}
	allIn := f.allIn
	f.mu.Unlock()
	if allIn != nil {
		select {
		case <-allIn:
		case <-time.After(10 * time.Second):
			f.mu.Lock()
			f.gateMissed = true
			f.mu.Unlock()
		}
	}
	defer func() {
		f.mu.Lock()
		f.inFlight--
		f.mu.Unlock()
	}()
	time.Sleep(f.delay[t.Name])
	if f.failFetch[t.Name] {
		return errors.New("download failed")
	}
	for _, b := range t.Binaries {
		if err := os.WriteFile(filepath.Join(dest, b), []byte("#!/bin/sh\n"), 0o755); err != nil {
			return err
		}
	}
	return nil
}

func testDeps(t *testing.T, cfgYAML string, src *fakeSrc) *Deps {
	t.Helper()
	home := t.TempDir()
	p := paths.Paths{Home: home, Config: home + "/config", Data: home + "/data", Cache: home + "/cache",
		State: home + "/state", Bin: home + "/bin", KrewRoot: home + "/krew"}
	if err := os.MkdirAll(p.Config, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.ConfigFile(), []byte(cfgYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(p.ConfigFile())
	if err != nil {
		t.Fatal(err)
	}
	cat, err := catalog.Load()
	if err != nil {
		t.Fatal(err)
	}
	return &Deps{
		Paths: p, Cfg: cfg, Catalog: cat, Store: store.Store{P: p}, Source: src,
		Target:      catalog.Target{OS: "linux", Arch: "amd64"},
		LookPath:    func(string) (string, error) { return "", errors.New("not found") },
		SysLookPath: func(string) (string, error) { return "", errors.New("not found") },
	}
}

// install makes name vers[active] the active managed version.
func install(t *testing.T, d *Deps, src *fakeSrc, name, ver string) {
	t.Helper()
	tool, _ := d.Catalog.Get(name)
	v, err := version.Parse(ver)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Store.Install(context.Background(), src, tool, v, d.Target, nil); err != nil {
		t.Fatal(err)
	}
	if err := d.Store.Activate(tool, v); err != nil {
		t.Fatal(err)
	}
}

func run(t *testing.T, d *Deps) (code int, stdout, stderr string) {
	t.Helper()
	var o, e bytes.Buffer
	code = runSync(context.Background(), d, &o, &e)
	return code, o.String(), e.String()
}

const k9sLatest = "version: 1\nclis:\n  k9s: {track: latest}\n"

func TestRunSyncExitCodes(t *testing.T) {
	t.Run("no config", func(t *testing.T) {
		d := &Deps{Paths: paths.Paths{Config: "/c/kgear", State: t.TempDir()}, CfgErr: fmt.Errorf("open: %w", fs.ErrNotExist)}
		// A previous good run must not survive as the "last sync".
		if err := apply.WriteSummary(d.Paths, apply.Summary{Changes: 3}); err != nil {
			t.Fatal(err)
		}
		code, out, errOut := run(t, d)
		want := "kgear: no config at /c/kgear/config.yaml; run kgear first to choose your tools\n"
		if code != 2 || out != "" || errOut != want {
			t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
		}
		s, err := apply.ReadSummary(d.Paths)
		if err != nil || s == nil || s.Failures != 1 || len(s.Errors) != 1 || !strings.Contains(s.Errors[0], "no config at") {
			t.Fatalf("summary %+v %v", s, err)
		}
	})
	t.Run("invalid config", func(t *testing.T) {
		d := &Deps{Paths: paths.Paths{State: t.TempDir()}, CfgErr: fmt.Errorf("clis.kubctl: unknown tool: %w", config.ErrInvalid)}
		code, _, errOut := run(t, d)
		if code != 2 || !strings.Contains(errOut, "clis.kubctl") {
			t.Fatalf("code=%d err=%q", code, errOut)
		}
		s, err := apply.ReadSummary(d.Paths)
		if err != nil || s == nil || s.Failures != 1 || len(s.Errors) != 1 || !strings.Contains(s.Errors[0], "clis.kubctl") {
			t.Fatalf("summary %+v %v", s, err)
		}
	})
	t.Run("lock held", func(t *testing.T) {
		src := &fakeSrc{}
		d := testDeps(t, k9sLatest, src)
		unlock, err := apply.Lock(d.Paths)
		if err != nil {
			t.Fatal(err)
		}
		defer unlock()
		code, out, errOut := run(t, d)
		if code != 3 || out != "" || errOut != "kgear: another kgear is running\n" {
			t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
		}
		if s, _ := apply.ReadSummary(d.Paths); s != nil {
			t.Errorf("summary written while locked: %+v", s)
		}
	})
	t.Run("action fails", func(t *testing.T) {
		src := &fakeSrc{versions: map[string][]string{"k9s": {"0.50.7"}}, failFetch: map[string]bool{"k9s": true}}
		d := testDeps(t, k9sLatest, src)
		code, out, errOut := run(t, d)
		if code != 1 || out != "" || !strings.Contains(errOut, "download failed") || !strings.Contains(errOut, "k9s") {
			t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
		}
		s, err := apply.ReadSummary(d.Paths)
		if err != nil || s == nil || s.Failures != 2 || s.Changes != 0 {
			t.Fatalf("summary %+v %v", s, err)
		}
	})
	t.Run("nothing to do", func(t *testing.T) {
		src := &fakeSrc{versions: map[string][]string{"k9s": {"0.50.7"}}}
		d := testDeps(t, k9sLatest, src)
		install(t, d, src, "k9s", "0.50.7")
		code, out, errOut := run(t, d)
		if code != 0 || out != "" || errOut != "" {
			t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
		}
		if s, _ := apply.ReadSummary(d.Paths); s == nil || s.Failures != 0 || s.Changes != 0 {
			t.Fatalf("summary %+v", s)
		}
	})
	t.Run("one upgrade", func(t *testing.T) {
		src := &fakeSrc{versions: map[string][]string{"k9s": {"0.50.6", "0.50.7"}}}
		d := testDeps(t, k9sLatest, src)
		install(t, d, src, "k9s", "0.50.6")
		code, out, errOut := run(t, d)
		if code != 0 || out != "upgraded k9s 0.50.6 -> 0.50.7\n" || errOut != "" {
			t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
		}
		if s, _ := apply.ReadSummary(d.Paths); s == nil || s.Changes != 1 {
			t.Fatalf("summary %+v", s)
		}
	})
	t.Run("first install", func(t *testing.T) {
		src := &fakeSrc{versions: map[string][]string{"k9s": {"0.50.7"}}}
		d := testDeps(t, k9sLatest, src)
		code, out, _ := run(t, d)
		if code != 0 || out != "installed k9s 0.50.7\n" {
			t.Fatalf("code=%d out=%q", code, out)
		}
	})
}

func TestRunSyncPlanErrorsExitOne(t *testing.T) {
	src := &fakeSrc{versions: map[string][]string{"k9s": {"0.50.6"}}}
	d := testDeps(t, k9sLatest, src)
	install(t, d, src, "k9s", "0.50.6")
	src.versErr = github.ErrRateLimited
	code, out, errOut := run(t, d)
	if code != 1 || out != "" || !strings.Contains(errOut, "GITHUB_TOKEN") {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	tool, _ := d.Catalog.Get("k9s")
	if act, err := d.Store.Active(tool); err != nil || act == nil || act.String() != "0.50.6" {
		t.Fatalf("active = %v, %v", act, err)
	}
	if s, _ := apply.ReadSummary(d.Paths); s == nil || s.Failures != 1 {
		t.Fatalf("summary %+v", s)
	}
}

// cron runs with PATH=/usr/bin:/bin: managed kubectl and helm exist only in
// the bin dir and krew only under its root, all reached by absolute path.
func TestRunSyncMinimalPath(t *testing.T) {
	t.Setenv("PATH", "/usr/bin:/bin")
	cfgYAML := "version: 1\nclis:\n  kubectl: {pin: 1.34.2}\n  helm: {pin: 3.19.0}\n" +
		"krew:\n  plugins: [ctx]\nhelm:\n  repos:\n    a: http://a.example\n"
	src := &fakeSrc{}
	d := testDeps(t, cfgYAML, src)
	d.LookPath = func(name string) (string, error) { return exec.LookPath(name) }
	install(t, d, src, "kubectl", "1.34.2")
	install(t, d, src, "helm", "3.19.0")
	if err := os.MkdirAll(filepath.Join(d.Paths.KrewRoot, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d.Paths.KrewRoot, "bin", "kubectl-krew"), []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}

	var bad []string
	f := &runner.Fake{
		Results: map[string]runner.Result{
			"kubectl krew list":      {Stdout: "ctx\n"},
			"kubectl krew update":    {},
			"kubectl krew upgrade":   {},
			"helm repo list -o json": {Stdout: `[{"name":"a","url":"http://a.example"}]`},
			"helm plugin list":       {Stdout: "NAME\tVERSION\tDESCRIPTION\n"},
			"helm repo update":       {},
		},
		OnRun: func(env []string, name string, _ []string) {
			if !filepath.IsAbs(name) || filepath.Dir(name) != d.Paths.Bin {
				bad = append(bad, "not the managed binary: "+name)
			}
			if filepath.Base(name) == "kubectl" {
				path := ""
				for _, e := range env {
					if strings.HasPrefix(e, "PATH=") {
						path = strings.TrimPrefix(e, "PATH=")
					}
				}
				if !strings.HasPrefix(path, filepath.Join(d.Paths.KrewRoot, "bin")+":"+d.Paths.Bin+":") {
					bad = append(bad, "krew env PATH = "+path)
				}
			}
		},
	}
	d.Krew = &krew.Krew{R: f, Root: d.Paths.KrewRoot, Kubectl: d.resolveBin("kubectl")}
	d.Helm = &helm.Helm{R: f, Bin: d.resolveBin("helm")}
	if d.Krew.Kubectl != filepath.Join(d.Paths.Bin, "kubectl") || d.Helm.Bin != filepath.Join(d.Paths.Bin, "helm") {
		t.Fatalf("resolved %q %q", d.Krew.Kubectl, d.Helm.Bin)
	}

	code, out, errOut := run(t, d)
	if code != 0 || out != "" || errOut != "" {
		t.Fatalf("code=%d out=%q err=%q calls=%v", code, out, errOut, f.Calls)
	}
	if len(bad) > 0 {
		t.Fatal(bad)
	}
	if len(f.Calls) < 6 {
		t.Fatalf("krew and helm were not exercised: %v", f.Calls)
	}
}

func TestDepsWiring(t *testing.T) {
	t.Setenv("PATH", t.TempDir()) // no helm or kubectl anywhere
	home := t.TempDir()
	p := paths.Paths{Home: home, Config: home + "/c", Data: home + "/d", Cache: home + "/ca", State: home + "/s",
		Bin: home + "/.local/bin", KrewRoot: home + "/.krew"}
	cfg := &config.Config{Version: 1, BinDir: "~/mybin", CLIs: map[string]config.Policy{"kubectl": {Kind: config.TrackLatest}}}
	getenv := func(k string) string {
		if k == "GITHUB_TOKEN" {
			return "tok"
		}
		return ""
	}
	d, err := deps(context.Background(), p, cfg, getenv)
	if err != nil {
		t.Fatal(err)
	}
	if d.Paths.Bin != home+"/mybin" {
		t.Errorf("binDir not applied: %q", d.Paths.Bin)
	}
	if d.Krew == nil {
		t.Fatalf("krew not wired")
	}
	if d.Krew.Kubectl != home+"/mybin/kubectl" || d.Krew.Root != home+"/.krew" {
		t.Errorf("krew = %+v", d.Krew)
	}
	if d.Helm != nil {
		t.Errorf("helm resolved although neither configured nor on PATH: %+v", d.Helm)
	}
	// The production runner is the guarded one: cluster commands are refused.
	if _, _, err := d.Krew.R.Run(context.Background(), nil, "/x/kubectl", "get", "pods"); !errors.Is(err, runner.ErrForbidden) {
		t.Errorf("runner is not guarded: %v", err)
	}
}

func TestRunSyncNoticesPrintedOnce(t *testing.T) {
	src := &fakeSrc{versions: map[string][]string{"yq": {"4.44.1", "5.0.0"}}}
	d := testDeps(t, "version: 1\nclis:\n  yq: {track: latest}\n", src)
	install(t, d, src, "yq", "4.44.1")
	notice := "yq 5.0.0 available (major update, pick it in the TUI)\n"
	for i, want := range []string{notice, "", ""} {
		if i == 2 {
			src.versions["yq"] = []string{"4.44.1", "6.0.0"}
			want = "yq 6.0.0 available (major update, pick it in the TUI)\n"
		}
		code, out, errOut := run(t, d)
		if code != 0 || out != want || errOut != "" {
			t.Fatalf("run %d: code=%d out=%q err=%q", i, code, out, errOut)
		}
	}
	if s, _ := apply.ReadSummary(d.Paths); s == nil || len(s.Notices) != 1 || s.Changes != 0 {
		t.Fatalf("summary %+v", s)
	}
}

func TestRunSyncFailedSwitchPrintsNoSuccessLine(t *testing.T) {
	src := &fakeSrc{versions: map[string][]string{"k9s": {"0.50.7"}}}
	d := testDeps(t, k9sLatest, src)
	// A regular file where the bin dir should be: install succeeds, Activate fails.
	if err := os.WriteFile(d.Paths.Bin, []byte("not a dir"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := run(t, d)
	if code != 1 || out != "" || !strings.Contains(errOut, "switch k9s to 0.50.7: ") {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	if s, _ := apply.ReadSummary(d.Paths); s == nil || s.Changes != 0 {
		t.Fatalf("summary %+v", s)
	}
}

func TestResolveBinOrder(t *testing.T) {
	src := &fakeSrc{}
	d := testDeps(t, "version: 1\n", src)
	d.LookPath = func(string) (string, error) { return "/on/path/helm", nil }
	if got := d.resolveBin("helm"); got != "/on/path/helm" {
		t.Errorf("PATH fallback: %q", got)
	}
	if err := os.MkdirAll(d.Paths.Bin, 0o755); err != nil {
		t.Fatal(err)
	}
	manual := filepath.Join(d.Paths.Bin, "helm")
	if err := os.WriteFile(manual, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := d.resolveBin("helm"); got != "/on/path/helm" {
		t.Errorf("non-executable file must be ignored: %q", got)
	}
	if err := os.Chmod(manual, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := d.resolveBin("helm"); got != manual {
		t.Errorf("hand-installed executable: %q", got)
	}
	d.LookPath = func(string) (string, error) { return "", errors.New("no") }
	if got := d.resolveBin("kubectl"); got != "" {
		t.Errorf("none: %q", got)
	}
}

// On the first run kubectl and helm are adopted from PATH: the config lists
// them, but the managed copies in the bin dir do not exist until the first
// apply. Observing must use the PATH binaries (they share ~/.krew and helm's
// repository config), or krew fails and every helm repo is re-added.
func TestFirstRunObservesPathBinaries(t *testing.T) {
	sys := t.TempDir()
	for _, b := range []string{"kubectl", "helm"} {
		if err := os.WriteFile(filepath.Join(sys, b), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", sys)
	cfgYAML := "version: 1\nclis:\n  kubectl: {pin: 1.34.2}\n  helm: {pin: 3.19.0}\n" +
		"krew:\n  plugins: [ctx]\nhelm:\n  repos:\n    a: http://a.example\n"
	src := &fakeSrc{}
	d := testDeps(t, cfgYAML, src)
	d.LookPath = exec.LookPath
	if err := os.MkdirAll(filepath.Join(d.Paths.KrewRoot, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d.Paths.KrewRoot, "bin", "kubectl-krew"), []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	var ran []string
	f := &runner.Fake{
		Results: map[string]runner.Result{
			"kubectl krew list":      {Stdout: "ctx\n"},
			"kubectl krew update":    {},
			"kubectl krew upgrade":   {},
			"helm repo list -o json": {Stdout: `[{"name":"a","url":"http://a.example"}]`},
			"helm plugin list":       {Stdout: "NAME\tVERSION\tDESCRIPTION\n"},
			"helm repo update":       {},
		},
		OnRun: func(_ []string, name string, args []string) {
			ran = append(ran, name+" "+strings.Join(args, " "))
		},
	}
	d.Runner = f
	d.wireTools()
	if d.Krew.Kubectl != filepath.Join(d.Paths.Bin, "kubectl") || d.Helm.Bin != filepath.Join(d.Paths.Bin, "helm") {
		t.Fatalf("execute must keep the managed paths: %q %q", d.Krew.Kubectl, d.Helm.Bin)
	}

	st := tuiDeps(context.Background(), d, true, nil).Observe(context.Background(), d.Cfg)
	if st.KrewErr != nil || st.HelmErr != nil {
		t.Fatalf("observe errors: krew %v, helm %v", st.KrewErr, st.HelmErr)
	}
	for _, r := range ran {
		if !strings.HasPrefix(r, sys+"/") {
			t.Errorf("observe ran %q, want the binary on PATH", r)
		}
	}
	if len(ran) == 0 {
		t.Fatal("observe ran neither krew nor helm")
	}
	for _, a := range plan.Build(d.Cfg, st, plan.Apply, plan.Removals{}).Actions {
		if a.Kind == plan.HelmRepoAdd || a.Kind == plan.KrewInstall || a.Kind == plan.BootstrapKrew {
			t.Errorf("apply plan has %v", a)
		}
	}

	f.Calls = nil
	code, _, errOut := run(t, d)
	if code != 0 || errOut != "" {
		t.Fatalf("sync: code=%d err=%q calls=%v", code, errOut, f.Calls)
	}
	for _, c := range f.Calls {
		if strings.HasPrefix(c, "helm repo add") || strings.HasPrefix(c, "kubectl krew install") {
			t.Errorf("sync ran %q", c)
		}
	}
}

func TestDescribeFailedPlainWords(t *testing.T) {
	cases := map[plan.Action]string{
		{Kind: plan.InstallCLI, Name: "kubectl", To: "1.34.2"}:                 "install kubectl 1.34.2",
		{Kind: plan.SwitchCLI, Name: "kubectl", From: "1.34.1", To: "1.34.2"}:  "switch kubectl to 1.34.2",
		{Kind: plan.RemoveCLI, Name: "k9s", To: "0.50.6"}:                      "remove k9s 0.50.6",
		{Kind: plan.DeactivateCLI, Name: "k9s"}:                                "deactivate k9s",
		{Kind: plan.MoveAside, From: "/b/kubectl", To: "/b/kubectl.pre-kgear"}: "move aside /b/kubectl",
		{Kind: plan.BootstrapKrew}:                                             "install krew",
		{Kind: plan.KrewUpdateIndex}:                                           "update krew index",
		{Kind: plan.KrewInstall, Name: "ctx"}:                                  "install krew plugin ctx",
		{Kind: plan.KrewUpgradeAll}:                                            "upgrade krew plugins",
		{Kind: plan.KrewUninstall, Name: "ctx"}:                                "uninstall krew plugin ctx",
		{Kind: plan.HelmRepoAdd, Name: "x", Detail: "http://x"}:                "add helm repo x",
		{Kind: plan.HelmRepoRemove, Name: "x"}:                                 "remove helm repo x",
		{Kind: plan.HelmRepoUpdate}:                                            "update helm repos",
		{Kind: plan.HelmPluginInstall, Name: "diff", Detail: "http://d"}:       "install helm plugin diff",
		{Kind: plan.HelmPluginUpdate, Name: "diff"}:                            "update helm plugin diff",
		{Kind: plan.HelmPluginUninstall, Name: "diff"}:                         "uninstall helm plugin diff",
	}
	for a, want := range cases {
		if got := describeFailed(a); got != want {
			t.Errorf("%s: got %q, want %q", a.Kind, got, want)
		}
	}
}

func TestSyncOutputUnchangedWithParallel(t *testing.T) {
	// helm comes first in plan order but its download finishes last.
	src := &fakeSrc{
		versions: map[string][]string{"helm": {"3.19.5", "3.19.6"}, "k9s": {"0.50.6", "0.50.7"}},
		delay:    map[string]time.Duration{"helm": 300 * time.Millisecond, "k9s": 50 * time.Millisecond},
	}
	d := testDeps(t, "version: 1\nclis:\n  helm: {track: latest}\n  k9s: {track: latest}\n", src)
	install(t, d, src, "helm", "3.19.5")
	install(t, d, src, "k9s", "0.50.6")
	// From here the two downloads wait for each other: in a row, the
	// first would wait in vain.
	src.together, src.allIn = 2, make(chan struct{})
	code, out, errOut := run(t, d)
	want := "upgraded helm 3.19.5 -> 3.19.6\nupgraded k9s 0.50.6 -> 0.50.7\n"
	if code != 0 || out != want || errOut != "" {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	if src.gateMissed || src.maxFlight > 2 {
		t.Errorf("both downloads at once: %v, max in flight %d (sync uses the parallel default)", !src.gateMissed, src.maxFlight)
	}
}

// sync never looks up releases for a pinned tool: a rate limit cannot fail
// a pin that is already right.
func TestSyncNeverFetchesForPins(t *testing.T) {
	src := &fakeSrc{versions: map[string][]string{"k9s": {"0.50.6"}}}
	d := testDeps(t, "version: 1\nclis:\n  k9s: {pin: 0.50.6}\n", src)
	install(t, d, src, "k9s", "0.50.6")
	src.versErr = errors.New("rate limited")
	if code, out, errOut := run(t, d); code != 0 || errOut != "" {
		t.Fatalf("code %d out %q err %q", code, out, errOut)
	}
}
