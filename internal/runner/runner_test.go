package runner

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestGuardBlocksClusterWrites(t *testing.T) {
	forbidden := [][]string{
		{"kubectl", "apply", "-f", "x"},
		{"kubectl", "delete", "ns", "x"},
		{"/abs/path/kubectl", "patch", "deploy/x", "-p", "{}"},
		{"/abs/path/kubectl.exe", "apply"},
		{"kubectl"},
		{"talosctl", "upgrade", "--nodes", "n"},
		{"talosctl", "--talosconfig", "c", "version"},
		{"/x/talosctl", "reset"},
		// leading-flag bypass attempts
		{"kubectl", "--context", "x", "apply", "-f", "y"},
		{"kubectl", "-n", "x", "krew", "list"},
		{"kubectl", "--kubeconfig=/k", "version"},
		{"kubectl", "-v=9", "version"},
		{"kubectl", "--as=admin", "krew", "list"},
		{"kubectl", "krew"},
		{"kubectl", "krew", "--help"},
		{"kubectl", "krew", "index", "add", "x", "y"},
		{"kubectl", "krew", "completion"},
		{"kubectl-1-34-2", "apply", "-f", "x"},
		{"/home/u/.local/bin/kubectl-1-34-2", "apply", "-f", "x"},
		{"talosctl-1-12-0-beta-1", "reset"},
		{"KUBECTL", "apply"},
		{"Kubectl.EXE", "delete", "ns", "x"},
		{"kubectl", "Version"},
		{"kubectl", " version"},
	}
	for _, c := range forbidden {
		f := &Fake{Results: map[string]Result{}}
		_, _, err := Guarded(f).Run(context.Background(), nil, c[0], c[1:]...)
		if !errors.Is(err, ErrForbidden) {
			t.Errorf("%v: want ErrForbidden, got %v", c, err)
		}
		if len(f.Calls) != 0 {
			t.Errorf("%v: inner runner was called: %v", c, f.Calls)
		}
	}
}

func TestGuardResolvesSymlinks(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "kubectl")
	if err := os.WriteFile(real, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	k := filepath.Join(dir, "k")
	if err := os.Symlink(real, k); err != nil {
		t.Fatal(err)
	}
	k2 := filepath.Join(dir, "k2") // chain
	if err := os.Symlink(k, k2); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{k, k2} {
		f := &Fake{}
		_, _, err := Guarded(f).Run(context.Background(), nil, n, "apply", "-f", "x")
		if !errors.Is(err, ErrForbidden) || len(f.Calls) != 0 {
			t.Errorf("%s apply: err=%v calls=%v", n, err, f.Calls)
		}
	}
	f := &Fake{Results: map[string]Result{"k version": {Stdout: "ok"}}}
	if _, _, err := Guarded(f).Run(context.Background(), nil, k, "version"); err != nil {
		t.Errorf("symlink to kubectl, version: %v", err)
	}
	// bare name resolved through PATH
	t.Setenv("PATH", dir)
	f = &Fake{}
	if _, _, err := Guarded(f).Run(context.Background(), nil, "k", "delete", "x"); !errors.Is(err, ErrForbidden) {
		t.Errorf("bare k via PATH: %v", err)
	}
	// dangling symlink that exists: fail closed
	dang := filepath.Join(dir, "dang")
	if err := os.Symlink(filepath.Join(dir, "nope"), dang); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Guarded(&Fake{}).Run(context.Background(), nil, dang, "x"); !errors.Is(err, ErrForbidden) {
		t.Errorf("dangling symlink: %v", err)
	}
}

func TestGuardAllowsReadOnlyAndOthers(t *testing.T) {
	allowed := [][]string{
		{"kubectl", "krew", "list"},
		{"kubectl", "krew", "search"},
		{"kubectl", "krew", "install", "ctx"},
		{"kubectl", "krew", "upgrade"},
		{"kubectl", "krew", "uninstall", "ctx"},
		{"kubectl", "krew", "update"},
		{"kubectl", "krew", "version"},
		{"kubectl", "krew", "info", "ctx"},
		{"kubectl", "version", "-o", "json"},
		{"/abs/kubectl", "version", "--client"},
		{"talosctl", "version", "--client"},
		{"kubectl-krew", "list"},
		{"kubectl-1-34-2", "version", "--client"},
		{"krew-linux_amd64", "install", "krew"},
		{"helm", "repo", "list"},
		{"crontab", "-l"},
		{"gh", "auth", "token"},
		{"/t/krew-linux_amd64", "install", "krew"},
	}
	for _, c := range allowed {
		f := &Fake{Results: map[string]Result{}}
		key := keyOf(c[0], c[1:])
		f.Results[key] = Result{Stdout: "ok"}
		out, _, err := Guarded(f).Run(context.Background(), nil, c[0], c[1:]...)
		if err != nil || string(out) != "ok" {
			t.Errorf("%v: out=%q err=%v", c, out, err)
		}
	}
}

func TestFakeUnexpectedCall(t *testing.T) {
	f := &Fake{}
	_, _, err := f.Run(context.Background(), nil, "/x/helm", "repo", "list")
	if err == nil || !strings.Contains(err.Error(), "fake: unexpected call: helm repo list") {
		t.Fatalf("got %v", err)
	}
}

func TestExecCapturesAndWrapsError(t *testing.T) {
	ctx := context.Background()
	out, errb, err := Exec{}.Run(ctx, []string{"DITTY_X=hello"}, "sh", "-c", `echo "$DITTY_X"; echo oops >&2`)
	if err != nil || strings.TrimSpace(string(out)) != "hello" || strings.TrimSpace(string(errb)) != "oops" {
		t.Fatalf("out=%q err=%q e=%v", out, errb, err)
	}
	_, errb, err = Exec{}.Run(ctx, nil, "sh", "-c", `echo boom >&2; exit 3`)
	if err == nil || !strings.Contains(err.Error(), "sh") || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("error lacks name or stderr: %v", err)
	}
	if strings.TrimSpace(string(errb)) != "boom" {
		t.Errorf("stderr = %q", errb)
	}
	long := `head -c 2000 /dev/zero | tr '\0' a >&2; echo END >&2; exit 1`
	_, _, err = Exec{}.Run(ctx, nil, "sh", "-c", long)
	if err == nil || len(err.Error()) > 700 || !strings.Contains(err.Error(), "END") {
		t.Fatalf("stderr not tail-trimmed: len=%d", len(err.Error()))
	}
}

func TestExecMissingBinaryWrapsNotFound(t *testing.T) {
	_, _, err := Exec{}.Run(context.Background(), nil, "dittybag-no-such-binary-xyz")
	if !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("got %v", err)
	}
}

func TestExecRunStdin(t *testing.T) {
	out, _, err := Exec{}.RunStdin(context.Background(), []byte("hello\n"), "cat")
	if err != nil || string(out) != "hello\n" {
		t.Fatalf("out=%q err=%v", out, err)
	}
}

func TestGuardedRunStdinChecksAndForwards(t *testing.T) {
	f := &Fake{Results: map[string]Result{"crontab -": {}}}
	gr := Guarded(f).(StdinRunner)
	if _, _, err := gr.RunStdin(context.Background(), []byte("x\n"), "crontab", "-"); err != nil {
		t.Fatal(err)
	}
	if string(f.Stdin["crontab -"]) != "x\n" {
		t.Errorf("stdin not forwarded: %q", f.Stdin)
	}
	f2 := &Fake{}
	_, _, err := gr2(f2).RunStdin(context.Background(), []byte("x"), "kubectl", "apply", "-f", "-")
	if !errors.Is(err, ErrForbidden) || len(f2.Calls) != 0 {
		t.Errorf("err=%v calls=%v", err, f2.Calls)
	}
}

func gr2(r Runner) StdinRunner { return Guarded(r).(StdinRunner) }

func TestGuardedStartChecks(t *testing.T) {
	f := &Fake{Results: map[string]Result{"xdg-open https://x.example": {}}}
	s := Guarded(f).(Starter)
	for _, args := range [][]string{{"apply", "-f", "x"}, {"--context", "a", "delete", "pod", "x"}} {
		if err := s.Start(context.Background(), "kubectl", args...); !errors.Is(err, ErrForbidden) {
			t.Fatalf("kubectl %v: %v", args, err)
		}
	}
	if err := s.Start(context.Background(), "talosctl", "reset"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("talosctl reset: %v", err)
	}
	if len(f.Calls) != 0 {
		t.Fatalf("forbidden starts reached the runner: %v", f.Calls)
	}
	if err := s.Start(context.Background(), "xdg-open", "https://x.example"); err != nil || len(f.Calls) != 1 {
		t.Fatalf("allowed start: %v %v", err, f.Calls)
	}
}

// Start returns as soon as the process runs; it never waits for it.
func TestExecStartDoesNotWait(t *testing.T) {
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "pid")
	script := filepath.Join(dir, "slow")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho $$ > "+pidFile+"\nexec sleep 30\n"), 0o755); err != nil {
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
	start := time.Now()
	if err := New().(Starter).Start(context.Background(), script, "https://x.example"); err != nil {
		t.Fatal(err)
	}
	// The script sleeps 30s; Start waits at most startGrace of it.
	if d := time.Since(start); d > 10*time.Second {
		t.Fatalf("Start waited %v", d)
	}
	if err := (Exec{}).Start(context.Background(), filepath.Join(dir, "missing")); err == nil {
		t.Fatal("starting a missing binary succeeded")
	}
}

// An opener that fails at once (no browser configured) is an error; one
// that exits cleanly at once is not. Neither waits out the grace period.
func TestExecStartEarlyExit(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	start := time.Now()
	err := (Exec{}).Start(context.Background(), write("fail", "echo no browser >&2; exit 3"), "https://x.example")
	if err == nil || !strings.Contains(err.Error(), "fail") || !strings.Contains(err.Error(), "3") {
		t.Fatalf("err = %v", err)
	}
	if err := (Exec{}).Start(context.Background(), write("ok", "exit 0"), "https://x.example"); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d >= startGrace {
		t.Fatalf("early exits waited %v", d)
	}
}
