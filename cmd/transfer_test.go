package cmd

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Andr0id88/kgear/internal/apply"
	"github.com/Andr0id88/kgear/internal/config"
	"github.com/Andr0id88/kgear/internal/paths"
	"github.com/Andr0id88/kgear/internal/version"
)

func transferEnv(t *testing.T) func(string) string {
	t.Helper()
	home := t.TempDir()
	return func(k string) string {
		if k == "HOME" {
			return home
		}
		return ""
	}
}

func transferRun(t *testing.T, env func(string) string, input string, args ...string) (string, error) {
	t.Helper()
	for _, k := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME", "KREW_ROOT"} {
		t.Setenv(k, env(k))
	}
	c := newRootCmd(BuildInfo{})
	c.SetArgs(args)
	var out bytes.Buffer
	c.SetOut(&out)
	c.SetErr(&out)
	c.SetIn(strings.NewReader(input))
	err := c.Execute()
	return out.String(), err
}

func TestSetupExportImportRoundTrip(t *testing.T) {
	src := transferEnv(t)
	p, _ := paths.Resolve(src)
	cfg := &config.Config{Version: 1, BinDir: "/old-machine/bin", CLIs: map[string]config.Policy{"kubectl": {Kind: config.Pin, Pin: version.V{Major: 1, Minor: 34, Patch: 2}}}, Krew: config.KrewConfig{Enabled: true, Plugins: []string{"neat"}}, Helm: config.HelmConfig{Repos: map[string]string{"example": "https://charts.example.com"}}}
	if err := config.Save(p.ConfigFile(), cfg); err != nil {
		t.Fatal(err)
	}
	out, err := transferRun(t, src, "", "export")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "binDir") || strings.Contains(out, "/old-machine") {
		t.Fatalf("machine path leaked: %s", out)
	}
	file := filepath.Join(t.TempDir(), "setup.yaml")
	if err := os.WriteFile(file, []byte(out), 0600); err != nil {
		t.Fatal(err)
	}
	dst := transferEnv(t)
	if out, err = transferRun(t, dst, "", "import", file, "--yes"); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	dp, _ := paths.Resolve(dst)
	got, err := config.Load(dp.ConfigFile())
	if err != nil {
		t.Fatal(err)
	}
	if got.CLIs["kubectl"] != cfg.CLIs["kubectl"] || !got.Krew.Enabled || len(got.Krew.Plugins) != 1 || got.Helm.Repos["example"] != cfg.Helm.Repos["example"] {
		t.Fatalf("round trip: %+v", got)
	}
	if _, ok := got.CLIs["helm"]; !ok {
		t.Fatal("missing Helm dependency on new machine")
	}
	if _, err := os.Stat(dp.Data); !os.IsNotExist(err) {
		t.Fatalf("import installed tools: %v", err)
	}
}

func TestSetupImportDryRunAndMerge(t *testing.T) {
	env := transferEnv(t)
	p, _ := paths.Resolve(env)
	cfg := &config.Config{Version: 1, BinDir: "~/bin", CLIs: map[string]config.Policy{"k9s": {Kind: config.TrackLatest}}, Helm: config.HelmConfig{Repos: map[string]string{"keep": "https://keep.example.com"}}}
	if err := config.Save(p.ConfigFile(), cfg); err != nil {
		t.Fatal(err)
	}
	original, _ := os.ReadFile(p.ConfigFile())
	file := filepath.Join(t.TempDir(), "setup.yaml")
	if err := os.WriteFile(file, []byte("version: 1\nbinDir: /elsewhere\nclis:\n  kubectl: {pin: '1.34.2'}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	out, err := transferRun(t, env, "", "import", file, "--dry-run")
	if err != nil || !strings.Contains(out, "kubectl") {
		t.Fatalf("preview: %v %s", err, out)
	}
	after, _ := os.ReadFile(p.ConfigFile())
	if !bytes.Equal(original, after) {
		t.Fatal("dry-run wrote config")
	}
	if out, err = transferRun(t, env, "", "import", file, "--yes"); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	got, _ := config.Load(p.ConfigFile())
	if got.BinDir != "~/bin" || len(got.CLIs) != 3 || got.Helm.Repos["keep"] == "" {
		t.Fatalf("merge lost local choices: %+v", got)
	}
}

func TestSetupImportRejectsInvalidWithoutChangingConfig(t *testing.T) {
	env := transferEnv(t)
	p, _ := paths.Resolve(env)
	if err := config.Save(p.ConfigFile(), config.Default()); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(p.ConfigFile())
	for _, content := range []string{"version: 1\nclis:\n  kubctl: {track: latest}\n", "version: 1\n---\nversion: 1\n", "version: 1\nhelm:\n  plugins:\n    diff: ''\n"} {
		file := filepath.Join(t.TempDir(), "bad.yaml")
		if err := os.WriteFile(file, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := transferRun(t, env, "", "import", file, "--yes"); err == nil {
			t.Fatalf("accepted %q", content)
		}
		after, _ := os.ReadFile(p.ConfigFile())
		if !bytes.Equal(before, after) {
			t.Fatal("invalid import changed config")
		}
	}
}

func TestSetupImportDeclineAndNonInteractiveLeaveSelectionAlone(t *testing.T) {
	env := transferEnv(t)
	p, _ := paths.Resolve(env)
	original := config.Default()
	if err := config.Save(p.ConfigFile(), original); err != nil {
		t.Fatal(err)
	}
	incoming := &config.Config{Version: 1, CLIs: map[string]config.Policy{"stern": {Kind: config.TrackLatest}}}
	for _, terminal := range []bool{true, false} {
		var out bytes.Buffer
		err := importSetup(p, incoming, false, false, terminal, strings.NewReader("n\n"), &out)
		if terminal && err != nil {
			t.Fatal(err)
		}
		if !terminal && err == nil {
			t.Fatal("noninteractive import saved without --yes")
		}
		got, _ := config.Load(p.ConfigFile())
		if !config.Equal(got, original) {
			t.Fatalf("selection changed: %s", out.String())
		}
	}
}

type editDuringReview struct {
	path string
	cfg  *config.Config
	done bool
}

func (r *editDuringReview) Read(p []byte) (int, error) {
	if r.done {
		return 0, io.EOF
	}
	r.done = true
	if err := config.Save(r.path, r.cfg); err != nil {
		return 0, err
	}
	return copy(p, "y\n"), nil
}

func TestSetupImportDoesNotOverwriteConcurrentEdit(t *testing.T) {
	env := transferEnv(t)
	p, _ := paths.Resolve(env)
	initial := config.Default()
	if err := config.Save(p.ConfigFile(), initial); err != nil {
		t.Fatal(err)
	}
	changed := config.Default()
	changed.CLIs["stern"] = config.Policy{Kind: config.TrackLatest}
	in := &editDuringReview{path: p.ConfigFile(), cfg: changed}
	var out bytes.Buffer
	err := importSetup(p, &config.Config{Version: 1}, false, false, true, in, &out)
	if err == nil || !strings.Contains(err.Error(), "changed during") {
		t.Fatalf("concurrent edit not reported: %v", err)
	}
	got, _ := config.Load(p.ConfigFile())
	if !config.Equal(got, changed) {
		t.Fatal("concurrent edit was lost")
	}
}

func TestSetupImportRespectsApplyLock(t *testing.T) {
	env := transferEnv(t)
	p, _ := paths.Resolve(env)
	unlock, err := apply.Lock(p)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	var out bytes.Buffer
	err = importSetup(p, config.Default(), true, false, false, strings.NewReader(""), &out)
	if !errors.Is(err, apply.ErrLocked) {
		t.Fatalf("lock ignored: %v", err)
	}
	if _, err := os.Stat(p.ConfigFile()); !os.IsNotExist(err) {
		t.Fatal("locked import saved config")
	}
}
