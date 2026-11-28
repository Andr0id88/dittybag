package probe

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Andr0id88/dittybag/internal/runner"
)

func TestVersion(t *testing.T) {
	f := &runner.Fake{Results: map[string]runner.Result{
		"kubectl version --client": {Stdout: "Client Version: v1.32.9\nKustomize Version: v5.5.0\n"},
		"stern --version":          {Stderr: "version: 1.31.0\n"},
		"argocd version --client":  {Stdout: "argocd: v0.0.0+unknown\n"},
		"k9s version --short":      {Err: errors.New("exit 1")},
		"yq --version":             {Stdout: "garbage\n"},
	}}
	ctx := context.Background()
	for _, c := range []struct {
		name string
		args []string
		want string
	}{
		{"/usr/bin/kubectl", []string{"version", "--client"}, "1.32.9"},
		{"/usr/bin/stern", []string{"--version"}, "1.31.0"},
		{"/usr/bin/argocd", []string{"version", "--client"}, ""},
		{"/usr/bin/k9s", []string{"version", "--short"}, ""},
		{"/usr/bin/yq", []string{"--version"}, ""},
	} {
		v, ok := Version(ctx, f, c.name, c.args)
		switch {
		case c.want == "" && ok:
			t.Errorf("%s: got %v, want none", c.name, v)
		case c.want != "" && (!ok || v.String() != c.want):
			t.Errorf("%s: got %v %v, want %s", c.name, v, ok, c.want)
		}
	}
}

// blockRunner blocks until its context is cancelled.
type blockRunner struct{}

func (blockRunner) Run(ctx context.Context, _ []string, _ string, _ ...string) ([]byte, []byte, error) {
	<-ctx.Done()
	return nil, nil, ctx.Err()
}

func TestVersionTimesOut(t *testing.T) {
	old := Timeout
	Timeout = 20 * time.Millisecond
	defer func() { Timeout = old }()
	if _, ok := Version(context.Background(), blockRunner{}, "/x/tool", nil); ok {
		t.Fatal("hung command reported a version")
	}
}

func exe(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestLookPathSkips(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix PATH semantics")
	}
	d := t.TempDir()
	a, b, c := filepath.Join(d, "a"), filepath.Join(d, "b"), filepath.Join(d, "c")
	exe(t, filepath.Join(a, "kubectl"))
	exe(t, filepath.Join(c, "kubectl"))
	if err := os.MkdirAll(b, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(b, "kubectl"), []byte("x"), 0o644); err != nil { // not executable
		t.Fatal(err)
	}
	pathEnv := strings.Join([]string{"", a, b, c}, string(os.PathListSeparator))
	skip := func(p string) bool { return p == filepath.Join(a, "kubectl") }
	got, err := LookPath(pathEnv, skip)("kubectl")
	if err != nil || got != filepath.Join(c, "kubectl") {
		t.Fatalf("got %q %v, want %s", got, err, filepath.Join(c, "kubectl"))
	}
	if _, err := LookPath(pathEnv, skip)("helm"); err == nil {
		t.Fatal("found a missing binary")
	}
	if got, err := LookPath(pathEnv, nil)("kubectl"); err != nil || got != filepath.Join(a, "kubectl") {
		t.Fatalf("nil skip: %q %v", got, err)
	}
}
