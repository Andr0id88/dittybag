package selfupdate

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Andr0id88/dittybag/internal/catalog"
	"github.com/Andr0id88/dittybag/internal/github"
	"github.com/Andr0id88/dittybag/internal/paths"
)

var tg = catalog.Target{OS: "linux", Arch: "amd64"}

func tarball(t *testing.T, content string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, f := range []struct{ name, body string }{{"README.md", "hi"}, {"dittybag", content}} {
		if err := tw.WriteHeader(&tar.Header{Name: f.name, Mode: 0o755, Size: int64(len(f.body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(f.body)); err != nil {
			t.Fatal(err)
		}
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

// release serves one release tag with the given asset bytes and the sum to
// publish for it ("" means the real sha256).
func release(t *testing.T, tag, newBin, sum string) (*github.Client, string) {
	t.Helper()
	ver := strings.TrimPrefix(tag, "v")
	asset := fmt.Sprintf("dittybag_%s_linux_amd64.tar.gz", ver)
	data := tarball(t, newBin)
	if sum == "" {
		h := sha256.Sum256(data)
		sum = hex.EncodeToString(h[:])
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/repos/Andr0id88/dittybag/releases", func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewEncoder(w).Encode([]map[string]any{{"tag_name": tag}}); err != nil {
			t.Error(err)
		}
	})
	mux.HandleFunc("/dl/"+tag+"/"+asset, func(w http.ResponseWriter, r *http.Request) {
		if _, err := w.Write(data); err != nil {
			t.Error(err)
		}
	})
	mux.HandleFunc("/dl/"+tag+"/checksums.txt", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "%s  other_file.tar.gz\n%s  %s\n", strings.Repeat("a", 64), sum, asset)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return &github.Client{BaseURL: srv.URL, HTTP: srv.Client()}, srv.URL + "/dl"
}

func setup(t *testing.T) (paths.Paths, string) {
	home := t.TempDir()
	exe := filepath.Join(home, "bin", "dittybag")
	if err := os.MkdirAll(filepath.Dir(exe), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	return paths.Paths{Home: home, Cache: filepath.Join(home, "cache")}, exe
}

func TestSelfUpdateReplacesBinary(t *testing.T) {
	p, exe := setup(t)
	gh, dl := release(t, "v1.3.0", "#!new binary", "")
	got, err := Update(t.Context(), gh, http.DefaultClient, p, "v1.2.0", exe, tg, false, dl)
	if err != nil || got != "1.3.0" {
		t.Fatalf("got %q, %v", got, err)
	}
	b, _ := os.ReadFile(exe)
	fi, _ := os.Stat(exe)
	if string(b) != "#!new binary" || fi.Mode().Perm() != 0o755 {
		t.Fatalf("exe = %q mode %v", b, fi.Mode())
	}
	if _, err := os.Stat(exe + ".new"); !os.IsNotExist(err) {
		t.Errorf(".new left behind: %v", err)
	}
	if ents, _ := os.ReadDir(filepath.Join(p.Cache, "tmp")); len(ents) != 0 {
		t.Errorf("temp dir left behind: %v", ents)
	}
}

func TestSelfUpdateChecksumMismatchKeepsOld(t *testing.T) {
	p, exe := setup(t)
	gh, dl := release(t, "v1.3.0", "evil", strings.Repeat("b", 64))
	got, err := Update(t.Context(), gh, http.DefaultClient, p, "1.2.0", exe, tg, false, dl)
	if err == nil || got != "" || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("got %q, %v", got, err)
	}
	if b, _ := os.ReadFile(exe); string(b) != "old" {
		t.Fatalf("exe changed to %q", b)
	}
	if _, err := os.Stat(exe + ".new"); !os.IsNotExist(err) {
		t.Errorf(".new left behind")
	}
}

func TestSelfUpdateNoopWhenCurrent(t *testing.T) {
	for _, cur := range []string{"v1.3.0", "1.3.0", "1.4.0"} {
		p, exe := setup(t)
		gh, dl := release(t, "v1.3.0", "new", "")
		got, err := Update(t.Context(), gh, http.DefaultClient, p, cur, exe, tg, false, dl)
		if err != nil || got != "" {
			t.Fatalf("%s: got %q, %v", cur, got, err)
		}
		if b, _ := os.ReadFile(exe); string(b) != "old" {
			t.Fatalf("%s: exe changed", cur)
		}
	}
}

func TestSelfUpdateDevBuild(t *testing.T) {
	for _, cur := range []string{"(devel)", "", "garbage"} {
		p, exe := setup(t)
		gh, dl := release(t, "v1.3.0", "new", "")
		_, err := Update(t.Context(), gh, http.DefaultClient, p, cur, exe, tg, false, dl)
		if err == nil || !strings.Contains(err.Error(), "development build; reinstall with install.sh") {
			t.Fatalf("%q: %v", cur, err)
		}
		if b, _ := os.ReadFile(exe); string(b) != "old" {
			t.Fatal("exe changed")
		}
		got, err := Update(t.Context(), gh, http.DefaultClient, p, cur, exe, tg, true, dl)
		if err != nil || got != "1.3.0" {
			t.Fatalf("%q force: %q %v", cur, got, err)
		}
	}
}

func TestSelfUpdateUnwritableDir(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root ignores directory modes")
	}
	p, exe := setup(t)
	if err := os.Chmod(filepath.Dir(exe), 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(filepath.Dir(exe), 0o755); err != nil {
			t.Error(err)
		}
	})
	gh, dl := release(t, "v1.3.0", "new", "")
	_, err := Update(t.Context(), gh, http.DefaultClient, p, "1.2.0", exe, tg, false, dl)
	if err == nil || !strings.Contains(err.Error(), "install.sh") {
		t.Fatalf("got %v", err)
	}
}
