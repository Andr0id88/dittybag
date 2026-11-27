package krew

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Andr0id88/dittybag/internal/catalog"
	"github.com/Andr0id88/dittybag/internal/github"
	"github.com/Andr0id88/dittybag/internal/paths"
	"github.com/Andr0id88/dittybag/internal/runner"
)

func newKrew(f *runner.Fake) Krew {
	return Krew{R: f, Root: "/k", Kubectl: "/b/kubectl"}
}

func fakeWith(key string, res runner.Result) *runner.Fake {
	return &runner.Fake{Results: map[string]runner.Result{key: res}}
}

func TestKrewListParsesTable(t *testing.T) {
	out := "PLUGIN  VERSION\nctx     v0.9.5\nns      v0.9.4\n"
	got, err := newKrew(fakeWith("kubectl krew list", runner.Result{Stdout: out})).List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"ctx": "v0.9.5", "ns": "v0.9.4"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
}

// krew prints names only when stdout is not a terminal, which is how we run it;
// versions then come from the install receipts.
func TestKrewListNamesOnlyUsesReceipts(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "receipts"), 0o755); err != nil {
		t.Fatal(err)
	}
	receipt := "apiVersion: krew.googlecontainertools.github.com/v1alpha2\nkind: Plugin\nmetadata:\n  name: ctx\nspec:\n  version: v0.9.5\n"
	if err := os.WriteFile(filepath.Join(root, "receipts", "ctx.yaml"), []byte(receipt), 0o644); err != nil {
		t.Fatal(err)
	}
	k := Krew{R: fakeWith("kubectl krew list", runner.Result{Stdout: "ctx\nns\n"}), Root: root, Kubectl: "/b/kubectl"}
	got, err := k.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"ctx": "v0.9.5", "ns": ""}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
}

func TestKrewListBadReceiptIsError(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "receipts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "receipts", "ctx.yaml"), []byte("spec: [unclosed\n  : :"), 0o644); err != nil {
		t.Fatal(err)
	}
	k := Krew{R: fakeWith("kubectl krew list", runner.Result{Stdout: "ctx\n"}), Root: root, Kubectl: "/b/kubectl"}
	got, err := k.List(context.Background())
	if err == nil || got != nil || !strings.Contains(err.Error(), "ctx") {
		t.Fatalf("malformed receipt: got %v, %v", got, err)
	}
	// unreadable (a directory where the file should be)
	if err := os.Remove(filepath.Join(root, "receipts", "ctx.yaml")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "receipts", "ctx.yaml"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := k.List(context.Background()); err == nil || !strings.Contains(err.Error(), "ctx") {
		t.Fatalf("unreadable receipt: %v", err)
	}
}

func TestKrewListEmpty(t *testing.T) {
	got, err := newKrew(fakeWith("kubectl krew list", runner.Result{Stdout: "\n"})).List(context.Background())
	if err != nil || len(got) != 0 {
		t.Fatalf("got %v, %v", got, err)
	}
}

func TestKrewListErrorIsError(t *testing.T) {
	got, err := newKrew(fakeWith("kubectl krew list", runner.Result{Err: errors.New("boom")})).List(context.Background())
	if err == nil || got != nil {
		t.Fatalf("want error and nil map, got %v, %v", got, err)
	}
}

func TestKrewEnvHasRootAndKubectlDir(t *testing.T) {
	t.Setenv("PATH", "/usr/bin:/bin")
	env := newKrew(nil).Env()
	want := []string{"PATH=/k/bin:/b:/usr/bin:/bin", "KREW_ROOT=/k"}
	if !reflect.DeepEqual(env, want) {
		t.Fatalf("got %v", env)
	}
}

func TestKrewPresent(t *testing.T) {
	root := t.TempDir()
	k := Krew{Root: root}
	if k.Present() {
		t.Fatal("present before install")
	}
	if err := os.MkdirAll(filepath.Join(root, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "bin", "kubectl-krew"), []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if !k.Present() {
		t.Fatal("not present after install")
	}
}

func TestKrewIndexParses(t *testing.T) {
	out := "NAME     DESCRIPTION                                          INSTALLED\n" +
		"ctx      Switch between contexts in your kubeconfig           yes\n" +
		"foo      Does a thing with many words in the description...   no\n" +
		"win-only Only on windows                                      unavailable on linux/amd64\n"
	got, err := newKrew(fakeWith("kubectl krew search", runner.Result{Stdout: out})).Index(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []IndexEntry{
		{"ctx", "Switch between contexts in your kubeconfig", true},
		{"foo", "Does a thing with many words in the description...", false},
		{"win-only", "Only on windows", false},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v", got)
	}
}

func TestKrewCommands(t *testing.T) {
	f := &runner.Fake{Results: map[string]runner.Result{
		"kubectl krew update":        {},
		"kubectl krew install ctx":   {},
		"kubectl krew upgrade":       {},
		"kubectl krew uninstall ctx": {},
	}}
	k := newKrew(f)
	ctx := context.Background()
	for _, err := range []error{k.UpdateIndex(ctx), k.Install(ctx, "ctx"), k.UpgradeAll(ctx), k.Uninstall(ctx, "ctx")} {
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(f.Calls) != 4 {
		t.Fatalf("calls = %v", f.Calls)
	}
}

func tarGz(t *testing.T, name, body string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	// real krew archives also carry LICENSE; the binary is "./krew-<os>_<arch>"
	for _, e := range []struct{ n, b string }{{"./LICENSE", "mit"}, {name, body}} {
		if err := tw.WriteHeader(&tar.Header{Name: e.n, Mode: 0o755, Size: int64(len(e.b)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(e.b)); err != nil {
			t.Fatal(err)
		}
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func bootstrapServer(t *testing.T, archive []byte, sum string) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/repos/kubernetes-sigs/krew/releases", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[{"tag_name":"v0.5.0","prerelease":false,"draft":false}]`)
	})
	base := "/kubernetes-sigs/krew/releases/download/v0.5.0/krew-linux_amd64.tar.gz"
	mux.HandleFunc(base, func(w http.ResponseWriter, r *http.Request) {
		if _, err := w.Write(archive); err != nil {
			t.Error(err)
		}
	})
	mux.HandleFunc(base+".sha256", func(w http.ResponseWriter, r *http.Request) { fmt.Fprintln(w, sum) })
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	old := downloadBase
	downloadBase = srv.URL
	t.Cleanup(func() { downloadBase = old })
	return srv
}

func TestBootstrapKrew(t *testing.T) {
	archive := tarGz(t, "./krew-linux_amd64", "#!/bin/sh\nexit 0\n")
	h := sha256.Sum256(archive)
	srv := bootstrapServer(t, archive, hex.EncodeToString(h[:]))
	p := paths.Paths{Cache: t.TempDir(), KrewRoot: filepath.Join(t.TempDir(), "krewroot")}
	gh := &github.Client{BaseURL: srv.URL, HTTP: srv.Client()}
	var ranIn string
	f := &runner.Fake{Results: map[string]runner.Result{"krew-linux_amd64 install krew": {}}}
	f.OnRun = func(env []string, name string, args []string) {
		ranIn = name
		fi, err := os.Stat(name)
		if err != nil || fi.Mode()&0o111 == 0 {
			t.Errorf("extracted krew not executable at %s: %v", name, err)
		}
		if !strings.HasPrefix(name, filepath.Join(p.Cache, "tmp")+string(filepath.Separator)) {
			t.Errorf("krew run outside cache tmp: %s", name)
		}
		found := false
		for _, e := range env {
			if e == "KREW_ROOT="+p.KrewRoot {
				found = true
			}
		}
		if !found {
			t.Errorf("KREW_ROOT missing from env %v", env)
		}
	}
	err := Bootstrap(context.Background(), p, gh, srv.Client(), f, catalog.Target{OS: "linux", Arch: "amd64"})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(f.Calls, []string{"krew-linux_amd64 install krew"}) {
		t.Fatalf("calls = %v", f.Calls)
	}
	if _, err := os.Stat(ranIn); !os.IsNotExist(err) {
		t.Errorf("temp dir not removed: %v", err)
	}
	ents, _ := os.ReadDir(filepath.Join(p.Cache, "tmp"))
	if len(ents) != 0 {
		t.Errorf("leftovers in tmp: %v", ents)
	}
}

func TestBootstrapKrewChecksumMismatch(t *testing.T) {
	archive := tarGz(t, "./krew-linux_amd64", "#!/bin/sh\n")
	srv := bootstrapServer(t, archive, strings.Repeat("0", 64))
	p := paths.Paths{Cache: t.TempDir(), KrewRoot: t.TempDir()}
	f := &runner.Fake{}
	err := Bootstrap(context.Background(), p, &github.Client{BaseURL: srv.URL, HTTP: srv.Client()}, srv.Client(), f, catalog.Target{OS: "linux", Arch: "amd64"})
	if err == nil {
		t.Fatal("want checksum error")
	}
	if len(f.Calls) != 0 {
		t.Errorf("ran krew despite bad checksum: %v", f.Calls)
	}
	ents, _ := os.ReadDir(filepath.Join(p.Cache, "tmp"))
	if len(ents) != 0 {
		t.Errorf("leftovers in tmp: %v", ents)
	}
}
