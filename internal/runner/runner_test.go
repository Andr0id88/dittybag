package runner

import (
	"context"
	"errors"
	"strings"
	"testing"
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
