package cmd

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Andr0id88/kgear/internal/doctor"
	"github.com/Andr0id88/kgear/internal/runner"
)

const otherCron = "0 1 * * * backup\n"

func TestTUIDepsCronInstallAndRemove(t *testing.T) {
	d := testDeps(t, k9sLatest, &fakeSrc{})
	f := &runner.Fake{Results: map[string]runner.Result{
		"crontab -l": {Stdout: otherCron},
		"crontab -":  {},
	}}
	d.Runner = f
	td := tuiDeps(context.Background(), d, false, nil)
	if err := td.CronInstall(context.Background(), "/opt/kgear"); err != nil {
		t.Fatal(err)
	}
	want := otherCron + "10 11 * * 1-5 /opt/kgear sync # kgear\n"
	if got := string(f.Stdin["crontab -"]); got != want {
		t.Fatalf("wrote %q, want %q", got, want)
	}
	// Remove writes back every other byte.
	f.Results["crontab -l"] = runner.Result{Stdout: want}
	if err := td.CronRemove(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := string(f.Stdin["crontab -"]); got != otherCron {
		t.Fatalf("remove wrote %q", got)
	}
}

func TestTUIDepsCronInstallRefusesTemporaryBuild(t *testing.T) {
	d := testDeps(t, k9sLatest, &fakeSrc{})
	f := &runner.Fake{Results: map[string]runner.Result{"crontab -l": {Stdout: otherCron}, "crontab -": {}}}
	d.Runner = f
	td := tuiDeps(context.Background(), d, false, nil)
	for _, bin := range []string{filepath.Join(os.TempDir(), "x", "kgear"), "/home/u/.cache/go-build/ab/exe/kgear", "/opt/kg\near"} {
		if err := td.CronInstall(context.Background(), bin); err == nil {
			t.Fatalf("%q: installed", bin)
		}
	}
	if len(f.Stdin) != 0 {
		t.Fatalf("wrote the crontab: %v", f.Calls)
	}
	// CronBinary gives the CLI's refusal message for the running binary.
	old := executable
	t.Cleanup(func() { executable = old })
	tmpBin := filepath.Join(os.TempDir(), "go-build123", "exe", "kgear")
	executable = func() (string, error) { return tmpBin, nil }
	_, err := td.CronBinary()
	if err == nil || err.Error() != tmpBin+" is a temporary build; a cron entry for it would break. Install kgear first (install.sh) and run cron install from there" {
		t.Fatalf("err %v", err)
	}
	executable = func() (string, error) { return "/opt/kgear", nil }
	if bin, err := td.CronBinary(); err != nil || bin != "/opt/kgear" {
		t.Fatalf("bin %q err %v", bin, err)
	}
	executable = func() (string, error) { return "", errors.New("no /proc") }
	if _, err := td.CronBinary(); err == nil {
		t.Fatal("no error")
	}
}

// Doctor runs the same checks as `kgear doctor`, through the fake
// runner. The local scope reads only the crontab; kubectl is asked only in
// the cluster scope.
func TestTUIDepsDoctor(t *testing.T) {
	d := testDeps(t, k9sLatest, &fakeSrc{})
	if err := os.MkdirAll(d.Paths.Bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d.Paths.Bin, "kubectl"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	const kube = "kubectl version -o json --request-timeout=5s"
	f := &runner.Fake{Results: map[string]runner.Result{
		"crontab -l": {Stdout: otherCron},
		kube:         {Stdout: `{"clientVersion":{"gitVersion":"v1.34.2"},"serverVersion":{"gitVersion":"v1.34.1"}}`},
	}}
	d.Runner = f
	env := map[string]string{"PATH": d.Paths.Bin, "SHELL": "/bin/sh"}
	td := tuiDepsEnv(context.Background(), d, false, nil, func(k string) string { return env[k] })
	checks, err := td.Doctor(context.Background(), doctor.Local)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]doctor.Status{}
	for _, c := range checks {
		got[c.Name] = c.Status
	}
	if got["config"] != doctor.OK || got["path-bin"] != doctor.OK || got["cron"] != doctor.WARN {
		t.Fatalf("checks %+v", checks)
	}
	if _, ok := got["kube-skew"]; ok {
		t.Fatal("local scope ran kube-skew")
	}
	for _, c := range f.Calls {
		if c != "crontab -l" {
			t.Fatalf("local scope ran %q", c)
		}
	}
	checks, err = td.Doctor(context.Background(), doctor.Cluster)
	if err != nil || len(checks) != 1 || checks[0].Name != "kube-skew" || checks[0].Status != doctor.OK {
		t.Fatalf("cluster scope: %+v %v", checks, err)
	}
	if f.Calls[len(f.Calls)-1] != kube {
		t.Fatalf("calls %v", f.Calls)
	}
	// A cancelled context is an error, not a list of failures.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := td.Doctor(ctx, doctor.Local); err == nil {
		t.Fatal("cancelled run without an error")
	}
}

func shadowFixture(t *testing.T) (*Deps, string, map[string]string) {
	t.Helper()
	src := &fakeSrc{versions: map[string][]string{"k9s": {"0.50.6"}}}
	d := testDeps(t, k9sLatest, src)
	install(t, d, src, "k9s", "0.50.6")
	sys := filepath.Join(d.Paths.Home, "sys")
	if err := os.MkdirAll(sys, 0o755); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(sys, "k9s")
	if err := os.WriteFile(old, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	d.Runner = &runner.Fake{}
	return d, old, map[string]string{"PATH": sys + ":" + d.Paths.Bin, "SHELL": "/bin/bash"}
}

func TestTUIDepsTakeoverPlan(t *testing.T) {
	d, old, env := shadowFixture(t)
	td := tuiDepsEnv(context.Background(), d, false, nil, func(k string) string { return env[k] })
	text, err := td.TakeoverPlan(context.Background())
	if err != nil || !strings.Contains(text.Text, "# 1. Manual installs\nrm "+old+"\n") {
		t.Fatalf("err %v text:\n%v", err, text)
	}
	if text.Commands != "rm "+old+"\n" {
		t.Fatalf("commands: %q", text.Commands)
	}
	if _, err := os.Stat(old); err != nil {
		t.Fatalf("takeover touched %s", old)
	}
	env["PATH"] = d.Paths.Bin
	if text, err = td.TakeoverPlan(context.Background()); err != nil || !strings.HasPrefix(text.Text, "Nothing to take over") {
		t.Fatalf("err %v text %v", err, text)
	}
}

func TestExitHintOnlyWithShadowingCopies(t *testing.T) {
	d, _, env := shadowFixture(t)
	getenv := func(k string) string { return env[k] }
	var b bytes.Buffer
	printExitHint(&b, d, d.Cfg, getenv)
	if b.String() != "Old copies still shadow managed tools: run kgear takeover\n" {
		t.Fatalf("hint %q", b.String())
	}
	b.Reset()
	env["PATH"] = d.Paths.Bin + ":" + filepath.Join(d.Paths.Home, "sys")
	printExitHint(&b, d, d.Cfg, getenv)
	if b.Len() != 0 {
		t.Fatalf("hint without shadowing copies: %q", b.String())
	}
	// Owners are never probed at exit.
	if calls := d.Runner.(*runner.Fake).Calls; len(calls) != 0 {
		t.Fatalf("ran %v", calls)
	}
}
