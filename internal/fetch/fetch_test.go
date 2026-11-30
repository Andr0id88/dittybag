package fetch

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Andr0id88/dittybag/internal/catalog"
)

func sha(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

func writeTemp(t *testing.T, b []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestVerifyMismatch(t *testing.T) {
	p := writeTemp(t, []byte("hello"))
	if err := Verify(p, sha([]byte("hello"))); err != nil {
		t.Fatal(err)
	}
	if err := Verify(p, strings.ToUpper(sha([]byte("hello")))); err != nil {
		t.Fatalf("uppercase hex should match: %v", err)
	}
	if err := Verify(p, sha([]byte("other"))); !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("want ErrChecksumMismatch, got %v", err)
	}
}

func serve(body string, status int) (*httptest.Server, *http.Client) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body)) // a short write fails the client side of the test
	}))
	return s, s.Client()
}

var (
	h1 = strings.Repeat("a", 64)
	h2 = strings.Repeat("b", 64)
	h3 = strings.Repeat("c", 64)
)

func TestExpectedSumFromSumsFile(t *testing.T) {
	s, hc := serve(h1+"  one.tgz\n"+h2+" *two.tgz\n"+strings.ToUpper(h3)+"  ./three.tgz\n", 200)
	defer s.Close()
	for asset, want := range map[string]string{"one.tgz": h1, "two.tgz": h2, "three.tgz": h3} {
		got, err := ExpectedSum(context.Background(), hc, catalog.Rendered{AssetName: asset, SumURL: s.URL, SumIsFile: true})
		if err != nil || got != want {
			t.Fatalf("%s: got %q, %v want %q", asset, got, err, want)
		}
	}
}

func TestExpectedSumBSD(t *testing.T) {
	body := "SHA512 (yq_linux_amd64.tar.gz) = " + strings.Repeat("f", 128) + "\n" +
		"SHA256 (./yq_linux_arm64.tar.gz) = " + h2 + "\n" +
		"SHA256 (yq_linux_amd64.tar.gz) = " + h1 + "\n"
	s, hc := serve(body, 200)
	defer s.Close()
	r := catalog.Rendered{AssetName: "yq_linux_amd64.tar.gz", SumURL: s.URL, SumIsFile: true, Format: "bsd"}
	if got, err := ExpectedSum(context.Background(), hc, r); err != nil || got != h1 {
		t.Fatalf("got %q, %v", got, err)
	}
	r.AssetName = "yq_linux_arm64.tar.gz"
	if got, err := ExpectedSum(context.Background(), hc, r); err != nil || got != h2 {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestExpectedSumBareHash(t *testing.T) {
	for _, body := range []string{h1 + "\n", h1 + "  kubectl\n"} {
		s, hc := serve(body, 200)
		got, err := ExpectedSum(context.Background(), hc, catalog.Rendered{AssetName: "kubectl", SumURL: s.URL})
		s.Close()
		if err != nil || got != h1 {
			t.Fatalf("body %q: got %q, %v", body, got, err)
		}
	}
	s, hc := serve("not a hash\n", 200)
	defer s.Close()
	if _, err := ExpectedSum(context.Background(), hc, catalog.Rendered{SumURL: s.URL}); err == nil {
		t.Fatal("want error for non-hex body")
	}
}

func TestExpectedSumMissingAsset(t *testing.T) {
	s, hc := serve(h1+"  one.tgz\n", 200)
	defer s.Close()
	_, err := ExpectedSum(context.Background(), hc, catalog.Rendered{AssetName: "nope.tgz", SumURL: s.URL, SumIsFile: true})
	if err == nil || !strings.Contains(err.Error(), "nope.tgz") {
		t.Fatalf("want error naming asset, got %v", err)
	}
}

func TestDownloadNon2xx(t *testing.T) {
	s, hc := serve("no", 404)
	defer s.Close()
	_, err := Download(context.Background(), hc, s.URL+"/x", t.TempDir(), nil)
	if err == nil || !strings.Contains(err.Error(), "404") || !strings.Contains(err.Error(), s.URL) {
		t.Fatalf("got %v", err)
	}
}

func TestDownloadOK(t *testing.T) {
	s, hc := serve("payload", 200)
	defer s.Close()
	dir := t.TempDir()
	p, err := Download(context.Background(), hc, s.URL, dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); string(b) != "payload" || filepath.Dir(p) != dir {
		t.Fatalf("bad download %q in %s", b, p)
	}
}

type ent struct {
	name, body string
	mode       byte
}

func tarGz(t *testing.T, ents ...ent) string {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range ents {
		typ := e.mode
		if typ == 0 {
			typ = tar.TypeReg
		}
		h := &tar.Header{Name: e.name, Typeflag: typ, Mode: 0o644, Size: int64(len(e.body))}
		if typ == tar.TypeSymlink {
			h.Linkname, h.Size = "target", 0
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Size > 0 {
			if _, err := tw.Write([]byte(e.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	tw.Close()
	gz.Close()
	return writeTemp(t, buf.Bytes())
}

func zipOf(t *testing.T, ents ...ent) string {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range ents {
		w, err := zw.Create(e.name)
		if err == nil {
			_, err = w.Write([]byte(e.body))
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	zw.Close()
	return writeTemp(t, buf.Bytes())
}

func checkExec(t *testing.T, dest, body string) {
	t.Helper()
	b, err := os.ReadFile(dest)
	if err != nil || string(b) != body {
		t.Fatalf("dest content %q, %v", b, err)
	}
	if fi, _ := os.Stat(dest); fi.Mode().Perm() != 0o755 {
		t.Fatalf("mode %v", fi.Mode())
	}
}

func TestExtractTarGz(t *testing.T) {
	a := tarGz(t, ent{"README", "r", 0}, ent{"linux-amd64/helm", "BIN", 0})
	dest := filepath.Join(t.TempDir(), "helm")
	if err := Extract(a, "tar.gz", "linux-amd64/helm", dest); err != nil {
		t.Fatal(err)
	}
	checkExec(t, dest, "BIN")
}

func TestExtractTarDotSlash(t *testing.T) {
	a := tarGz(t, ent{"./yq_linux_amd64", "YQ", 0})
	dest := filepath.Join(t.TempDir(), "yq")
	if err := Extract(a, "tar.gz", "yq_linux_amd64", dest); err != nil {
		t.Fatal(err)
	}
	checkExec(t, dest, "YQ")
}

func TestExtractZip(t *testing.T) {
	a := zipOf(t, ent{"x/tool", "ZIP", 0})
	dest := filepath.Join(t.TempDir(), "tool")
	if err := Extract(a, "zip", "x/tool", dest); err != nil {
		t.Fatal(err)
	}
	checkExec(t, dest, "ZIP")
}

func TestExtractNone(t *testing.T) {
	a := writeTemp(t, []byte("RAW"))
	dest := filepath.Join(t.TempDir(), "kubectl")
	if err := Extract(a, "none", "", dest); err != nil {
		t.Fatal(err)
	}
	checkExec(t, dest, "RAW")
}

func TestExtractRejectsZipSlip(t *testing.T) {
	for name, a := range map[string]string{
		"tar dotdot": tarGz(t, ent{"../evil", "x", 0}),
		"tar abs":    tarGz(t, ent{"/etc/evil", "x", 0}),
		"zip dotdot": zipOf(t, ent{"a/../../evil", "x", 0}),
	} {
		format := "tar.gz"
		if strings.HasPrefix(name, "zip") {
			format = "zip"
		}
		dest := filepath.Join(t.TempDir(), "out")
		if err := Extract(a, format, "evil", dest); err == nil {
			t.Errorf("%s: want error", name)
		}
		if _, err := os.Stat(dest); err == nil {
			t.Errorf("%s: dest must not exist", name)
		}
	}
}

func TestExtractMissingBinPath(t *testing.T) {
	var ents []ent
	for i := 0; i < 15; i++ {
		ents = append(ents, ent{"f" + string(rune('a'+i)), "x", 0})
	}
	a := tarGz(t, ents...)
	err := Extract(a, "tar.gz", "wanted/bin", filepath.Join(t.TempDir(), "o"))
	if err == nil || !strings.Contains(err.Error(), "wanted/bin") || !strings.Contains(err.Error(), "fa") || strings.Contains(err.Error(), "fl") {
		t.Fatalf("want error naming binPath and 10 entries, got %v", err)
	}
}

func TestExtractIgnoresNonRegular(t *testing.T) {
	a := tarGz(t, ent{"tool", "", tar.TypeSymlink})
	if err := Extract(a, "tar.gz", "tool", filepath.Join(t.TempDir(), "o")); err == nil {
		t.Fatal("symlink entry must not satisfy binPath")
	}
}

type progressCall struct{ done, total int64 }

func record(calls *[]progressCall) func(done, total int64) {
	return func(done, total int64) { *calls = append(*calls, progressCall{done, total}) }
}

func TestDownloadProgressWithContentLength(t *testing.T) {
	body := strings.Repeat("x", 100_000)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "100000")
		_, _ = w.Write([]byte(body))
	}))
	defer s.Close()
	var calls []progressCall
	if _, err := Download(context.Background(), s.Client(), s.URL, t.TempDir(), record(&calls)); err != nil {
		t.Fatal(err)
	}
	if len(calls) == 0 {
		t.Fatal("onProgress never called")
	}
	if last := calls[len(calls)-1]; last != (progressCall{100_000, 100_000}) {
		t.Fatalf("last call = %+v, want done=total=100000", last)
	}
}

func TestDownloadProgressWithoutContentLength(t *testing.T) {
	// Several flushed writes 30ms apart: the body is chunked (no
	// Content-Length) and spans a few 100ms throttle windows.
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for range 20 {
			_, _ = w.Write([]byte(strings.Repeat("y", 1000)))
			w.(http.Flusher).Flush()
			time.Sleep(30 * time.Millisecond)
		}
	}))
	defer s.Close()
	var calls []progressCall
	if _, err := Download(context.Background(), s.Client(), s.URL, t.TempDir(), record(&calls)); err != nil {
		t.Fatal(err)
	}
	if len(calls) < 2 {
		t.Fatalf("want intermediate calls and a final one, got %+v", calls)
	}
	// 600ms of body at most every 100ms plus the final call.
	if len(calls) > 8 {
		t.Fatalf("not throttled: %d calls", len(calls))
	}
	for i, c := range calls {
		if c.total != -1 {
			t.Fatalf("call %d total = %d, want -1", i, c.total)
		}
		if i > 0 && c.done < calls[i-1].done {
			t.Fatalf("done went backwards: %+v", calls)
		}
	}
	if last := calls[len(calls)-1]; last.done != 20_000 {
		t.Fatalf("last done = %d, want 20000", last.done)
	}
}
