package cmd

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Andr0id88/dittybag/internal/apply"
	"github.com/Andr0id88/dittybag/internal/config"
)

func runInstallT(t *testing.T, d *Deps, wire func(*config.Config) (*Deps, error), specs ...string) (int, string, string) {
	t.Helper()
	var o, e bytes.Buffer
	code := runInstall(context.Background(), d, specs, false, wire, &o, &e)
	return code, o.String(), e.String()
}

func noWire(*config.Config) (*Deps, error) { return nil, fmt.Errorf("wire must not be called") }

func TestInstallAddsTools(t *testing.T) {
	src := &fakeSrc{versions: map[string][]string{"yq": {"4.44.1", "4.45.0"}, "talosctl": {"1.11.3", "1.11.5", "1.12.0"}}}
	d := testDeps(t, k9sLatest, src)
	code, out, errOut := runInstallT(t, d, noWire, "yq", "talosctl@1.11")
	want := "installed talosctl 1.11.5\ninstalled yq 4.45.0\n"
	if code != 0 || out != want || errOut != "" {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	for tool, pol := range map[string]string{"k9s": "latest", "yq": "latest", "talosctl": "1.11.x"} {
		if got := policyOf(t, d, tool); got != pol {
			t.Errorf("%s policy = %q, want %q", tool, got, pol)
		}
	}
	if s, _ := apply.ReadSummary(d.Paths); s != nil {
		t.Errorf("install wrote the sync summary: %+v", s)
	}
}

func TestInstallKeepsAnExistingPolicy(t *testing.T) {
	src := &fakeSrc{versions: map[string][]string{"k9s": {"0.50.6", "0.50.7"}}}
	d := testDeps(t, "version: 1\nclis:\n  k9s: {pin: 0.50.6}\n", src)
	code, out, errOut := runInstallT(t, d, noWire, "k9s")
	if code != 0 || out != "installed k9s 0.50.6\n" || errOut != "" {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	if got := policyOf(t, d, "k9s"); got != "pin 0.50.6" {
		t.Errorf("policy = %q", got)
	}
	code, out, _ = runInstallT(t, d, noWire, "k9s@0.50.7")
	if code != 0 || out != "upgraded k9s 0.50.6 -> 0.50.7\n" || policyOf(t, d, "k9s") != "pin 0.50.7" {
		t.Fatalf("code=%d out=%q policy=%q", code, out, policyOf(t, d, "k9s"))
	}
}

func TestInstallWithoutConfigCreatesOne(t *testing.T) {
	src := &fakeSrc{versions: map[string][]string{"k9s": {"0.50.7"}}}
	full := testDeps(t, "version: 1\n", src)
	if err := os.Remove(full.Paths.ConfigFile()); err != nil {
		t.Fatal(err)
	}
	d := &Deps{Paths: full.Paths, CfgErr: fmt.Errorf("open: %w", fs.ErrNotExist)}
	var wired *config.Config
	wire := func(cfg *config.Config) (*Deps, error) {
		wired = cfg
		c := *full
		c.Cfg = cfg
		return &c, nil
	}
	code, out, errOut := runInstallT(t, d, wire, "k9s")
	want := fmt.Sprintf("created %s\ninstalled k9s 0.50.7\n", d.Paths.ConfigFile())
	if code != 0 || out != want || errOut != "" {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	cfg, err := config.Load(d.Paths.ConfigFile())
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Version != 1 || len(cfg.CLIs) != 1 || policyText(cfg.CLIs["k9s"]) != "latest" || len(cfg.Krew.Plugins)+len(cfg.Helm.Repos) != 0 {
		t.Errorf("config = %+v", cfg)
	}
	if wired == nil || wired.Version != 1 {
		t.Errorf("wired with %+v", wired)
	}
}

func TestInstallRejectsBadArguments(t *testing.T) {
	for _, spec := range []string{"k9", "k9s@x.y", "k9s@0.99.0", "k9s@"} {
		t.Run(spec, func(t *testing.T) {
			src := &fakeSrc{versions: map[string][]string{"k9s": {"0.50.7"}}}
			d := testDeps(t, k9sLatest, src)
			before, _ := os.ReadFile(d.Paths.ConfigFile())
			code, out, errOut := runInstallT(t, d, noWire, "yq", spec)
			if code != 2 || out != "" || !strings.HasPrefix(errOut, "dittybag: ") {
				t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
			}
			if after, _ := os.ReadFile(d.Paths.ConfigFile()); !bytes.Equal(before, after) {
				t.Errorf("config changed:\n%s", after)
			}
		})
	}
	t.Run("no config is not created for a bad tool", func(t *testing.T) {
		dir := t.TempDir()
		d := testDeps(t, "version: 1\n", &fakeSrc{})
		d.Paths.Config = filepath.Join(dir, "cfg")
		nd := &Deps{Paths: d.Paths, CfgErr: fmt.Errorf("open: %w", fs.ErrNotExist)}
		wire := func(cfg *config.Config) (*Deps, error) { c := *d; c.Cfg = cfg; return &c, nil }
		code, _, errOut := runInstallT(t, nd, wire, "k9")
		if code != 2 || !strings.Contains(errOut, "k9s") {
			t.Fatalf("code=%d err=%q", code, errOut)
		}
		if _, err := os.Stat(nd.Paths.ConfigFile()); err == nil {
			t.Error("config created")
		}
	})
	t.Run("invalid config", func(t *testing.T) {
		d := &Deps{CfgErr: fmt.Errorf("clis.kubctl: unknown tool: %w", config.ErrInvalid)}
		if code, _, errOut := runInstallT(t, d, noWire, "k9s"); code != 2 || !strings.Contains(errOut, "clis.kubctl") {
			t.Fatalf("code=%d err=%q", code, errOut)
		}
	})
}

func TestInstallLockHeld(t *testing.T) {
	d := testDeps(t, k9sLatest, &fakeSrc{versions: map[string][]string{"yq": {"4.45.0"}}})
	unlock, err := apply.Lock(d.Paths)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	code, out, errOut := runInstallT(t, d, noWire, "yq")
	if code != 3 || out != "" || errOut != "dittybag: another dittybag is running\n" {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	if policyOf(t, d, "yq") != "" {
		t.Error("config saved while locked")
	}
}

func runRemoveT(t *testing.T, d *Deps, yes, tty bool, stdin string, tools ...string) (int, string, string) {
	t.Helper()
	var o, e bytes.Buffer
	code := runRemove(context.Background(), d, tools, yes, tty, strings.NewReader(stdin), &o, &e)
	return code, o.String(), e.String()
}

func removeDeps(t *testing.T) *Deps {
	t.Helper()
	src := &fakeSrc{}
	d := testDeps(t, "version: 1\nclis:\n  k9s: {track: latest}\n  yq: {track: latest}\n", src)
	install(t, d, src, "k9s", "0.50.6")
	install(t, d, src, "k9s", "0.50.7")
	return d
}

func TestRemoveListsWhatGoes(t *testing.T) {
	d := removeDeps(t)
	b := d.Paths.Bin
	code, out, errOut := runRemoveT(t, d, true, false, "", "k9s")
	want := "k9s: config entry\n" +
		"k9s: version 0.50.7 (active)\n" +
		"k9s: version 0.50.6\n" +
		"k9s: link " + b + "/k9s\n" +
		"k9s: link " + b + "/k9s-0-50-7\n" +
		"k9s: link " + b + "/k9s-0-50-6\n" +
		"removed k9s from the config\n" +
		"removed k9s 0.50.6\n" +
		"deactivated k9s\n" +
		"removed k9s 0.50.7\n"
	if code != 0 || out != want || errOut != "" {
		t.Fatalf("code=%d err=%q out:\n%s\nwant:\n%s", code, errOut, out, want)
	}
	if policyOf(t, d, "k9s") != "" || policyOf(t, d, "yq") != "latest" {
		t.Error("config not updated as expected")
	}
	if vs, _ := d.Store.Installed("k9s"); len(vs) != 0 {
		t.Errorf("still installed: %v", vs)
	}
	if ents, _ := os.ReadDir(b); len(ents) != 0 {
		t.Errorf("bin dir: %v", ents)
	}
	if s, _ := apply.ReadSummary(d.Paths); s != nil {
		t.Errorf("remove wrote the sync summary: %+v", s)
	}
}

func TestRemoveConfirmation(t *testing.T) {
	t.Run("non-tty without --yes refuses", func(t *testing.T) {
		d := removeDeps(t)
		code, _, errOut := runRemoveT(t, d, false, false, "y\n", "k9s")
		if code != 1 || !strings.Contains(errOut, "--yes") {
			t.Fatalf("code=%d err=%q", code, errOut)
		}
		if policyOf(t, d, "k9s") == "" || activeOf(t, d, "k9s") != "0.50.7" {
			t.Error("removed without confirmation")
		}
	})
	t.Run("declined", func(t *testing.T) {
		d := removeDeps(t)
		code, out, _ := runRemoveT(t, d, false, true, "n\n", "k9s")
		if code != 0 || !strings.Contains(out, "Remove k9s? [y/N] ") || !strings.HasSuffix(out, "nothing removed\n") {
			t.Fatalf("code=%d out=%q", code, out)
		}
		if policyOf(t, d, "k9s") == "" || activeOf(t, d, "k9s") != "0.50.7" {
			t.Error("removed after no")
		}
	})
	t.Run("accepted", func(t *testing.T) {
		d := removeDeps(t)
		code, out, _ := runRemoveT(t, d, false, true, "y\n", "k9s", "yq")
		if code != 0 || !strings.Contains(out, "Remove 2 tools? [y/N] ") || !strings.Contains(out, "removed yq from the config\n") {
			t.Fatalf("code=%d out=%q", code, out)
		}
		if policyOf(t, d, "k9s") != "" || policyOf(t, d, "yq") != "" || activeOf(t, d, "k9s") != "" {
			t.Error("not removed")
		}
	})
}

func TestRemoveErrors(t *testing.T) {
	t.Run("unknown tool", func(t *testing.T) {
		d := removeDeps(t)
		code, _, errOut := runRemoveT(t, d, true, false, "", "k9")
		if code != 2 || !strings.Contains(errOut, "k9s") {
			t.Fatalf("code=%d err=%q", code, errOut)
		}
	})
	t.Run("neither configured nor installed", func(t *testing.T) {
		d := removeDeps(t)
		code, out, errOut := runRemoveT(t, d, true, false, "", "k9s", "stern")
		if code != 1 || out != "" || !strings.Contains(errOut, "stern is not configured or installed") {
			t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
		}
		if policyOf(t, d, "k9s") == "" {
			t.Error("k9s removed although the command failed")
		}
	})
	t.Run("lock held", func(t *testing.T) {
		d := removeDeps(t)
		unlock, err := apply.Lock(d.Paths)
		if err != nil {
			t.Fatal(err)
		}
		defer unlock()
		// The preview comes first: the lock is taken only after the answer.
		code, out, errOut := runRemoveT(t, d, true, false, "", "k9s")
		if code != 3 || !strings.HasPrefix(out, "k9s: config entry\n") || strings.Contains(out, "removed") ||
			errOut != "dittybag: another dittybag is running\n" {
			t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
		}
		if policyOf(t, d, "k9s") == "" || activeOf(t, d, "k9s") != "0.50.7" {
			t.Error("removed while locked")
		}
	})
	t.Run("config missing", func(t *testing.T) {
		d := removeDeps(t)
		d = &Deps{Paths: d.Paths, CfgErr: fmt.Errorf("open: %w", fs.ErrNotExist)}
		code, _, errOut := runRemoveT(t, d, true, false, "", "k9s")
		if code != 2 || !strings.Contains(errOut, "no config at") {
			t.Fatalf("code=%d err=%q", code, errOut)
		}
	})
}

// A tool that was installed but is no longer configured can still be removed.
func TestRemoveInstalledButNotConfigured(t *testing.T) {
	src := &fakeSrc{}
	d := testDeps(t, "version: 1\n", src)
	install(t, d, src, "k9s", "0.50.7")
	code, out, errOut := runRemoveT(t, d, true, false, "", "k9s")
	if code != 0 || errOut != "" || strings.Contains(out, "config") || !strings.HasSuffix(out, "deactivated k9s\nremoved k9s 0.50.7\n") {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
}
