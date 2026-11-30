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

	"github.com/Andr0id88/dittybag/internal/config"
	"github.com/Andr0id88/dittybag/internal/paths"
	"github.com/Andr0id88/dittybag/internal/runner"
)

func runTakeoverFor(t *testing.T, d *Deps, env map[string]string) (code int, stdout, stderr string) {
	t.Helper()
	var o, e bytes.Buffer
	code = runTakeover(context.Background(), d, func(k string) string { return env[k] }, &o, &e)
	return code, o.String(), e.String()
}

func TestTakeoverConfigErrors(t *testing.T) {
	d := &Deps{Paths: paths.Paths{Config: "/c/dittybag"}, CfgErr: fmt.Errorf("open: %w", fs.ErrNotExist)}
	code, out, errOut := runTakeoverFor(t, d, nil)
	want := "dittybag: no config at /c/dittybag/config.yaml; run dittybag first to choose your tools\n"
	if code != 2 || out != "" || errOut != want {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	d = &Deps{CfgErr: fmt.Errorf("clis.kubctl: unknown tool: %w", config.ErrInvalid)}
	code, _, errOut = runTakeoverFor(t, d, nil)
	if code != 2 || !strings.Contains(errOut, "clis.kubctl") {
		t.Fatalf("code=%d err=%q", code, errOut)
	}
}

func TestTakeoverPrintsCommandsAndRunsNothing(t *testing.T) {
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
	fake := &runner.Fake{}
	d.Runner = fake
	code, out, errOut := runTakeoverFor(t, d, map[string]string{"PATH": sys + ":" + d.Paths.Bin, "SHELL": "/bin/bash"})
	if code != 0 || errOut != "" {
		t.Fatalf("code=%d err=%q", code, errOut)
	}
	if !strings.Contains(out, "# 1. Manual installs\nrm "+old+"\n") || strings.Contains(out, "\x1b") {
		t.Fatalf("out:\n%s", out)
	}
	if _, err := os.Stat(old); err != nil {
		t.Fatalf("takeover touched %s: %v", old, err)
	}
	if len(fake.Calls) != 0 {
		t.Fatalf("ran %v with no package manager found", fake.Calls)
	}
}

func TestTakeoverNothingToDo(t *testing.T) {
	src := &fakeSrc{versions: map[string][]string{"k9s": {"0.50.6"}}}
	d := testDeps(t, k9sLatest, src)
	install(t, d, src, "k9s", "0.50.6")
	code, out, _ := runTakeoverFor(t, d, map[string]string{"PATH": d.Paths.Bin + ":/nonexistent"})
	want := "Nothing to take over: every managed tool already resolves to " + d.Paths.Bin + ".\n"
	if code != 0 || out != want {
		t.Fatalf("code=%d out=%q", code, out)
	}
}

func TestTakeoverReadErrorExitsOne(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads any dir")
	}
	src := &fakeSrc{versions: map[string][]string{"k9s": {"0.50.6"}}}
	d := testDeps(t, k9sLatest, src)
	install(t, d, src, "k9s", "0.50.6")
	locked := filepath.Join(d.Paths.Home, "locked")
	if err := os.Mkdir(locked, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
	code, out, errOut := runTakeoverFor(t, d, map[string]string{"PATH": locked + ":" + d.Paths.Bin})
	if code != 1 || !strings.Contains(out, "# could not read "+locked) || !strings.Contains(errOut, locked) {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
}

func TestTakeoverHintCountsOnlyShadowingCopies(t *testing.T) {
	src := &fakeSrc{versions: map[string][]string{"k9s": {"0.50.6"}}}
	d := testDeps(t, k9sLatest, src)
	install(t, d, src, "k9s", "0.50.6")
	sys := filepath.Join(d.Paths.Home, "sys")
	if err := os.MkdirAll(sys, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sys, "k9s"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	after := func(k string) string { return map[string]string{"PATH": d.Paths.Bin + ":" + sys}[k] }
	if n, path := takeoverHint(d, after); n != 0 || path {
		t.Fatalf("after the bin dir: %d, %v", n, path)
	}
	before := func(k string) string { return map[string]string{"PATH": sys + ":" + d.Paths.Bin}[k] }
	if n, path := takeoverHint(d, before); n != 1 || path {
		t.Fatalf("before the bin dir: %d, %v", n, path)
	}
}
