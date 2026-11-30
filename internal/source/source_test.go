package source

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
	"testing"
	"time"

	"github.com/Andr0id88/kgear/internal/catalog"
	"github.com/Andr0id88/kgear/internal/fetch"
	"github.com/Andr0id88/kgear/internal/github"
	"github.com/Andr0id88/kgear/internal/version"
)

func mustV(t *testing.T, s string) version.V {
	t.Helper()
	v, err := version.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestVersionsTagPrefix(t *testing.T) {
	rels := []github.Release{
		{Tag: "kustomize/v5.4.3"}, {Tag: "api/v0.17.0"}, {Tag: "kustomize/v5.5.0"},
		{Tag: "kustomize/garbage"}, {Tag: "v1.0.0"}, {Tag: "kustomize/v6.0.0-beta.1", Prerelease: true},
	}
	got := versionsFrom(rels, "kustomize/")
	want := []string{"6.0.0-beta.1", "5.5.0", "5.4.3"}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i, w := range want {
		if got[i].String() != w {
			t.Fatalf("got %v want %v", got, want)
		}
	}
	// no prefix: slash tags excluded
	got = versionsFrom(rels, "")
	if len(got) != 1 || got[0].String() != "1.0.0" {
		t.Fatalf("no prefix: got %v", got)
	}
}

func makeTarGz(t *testing.T, name, body string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(body))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write([]byte(body)); err != nil {
		t.Fatal(err)
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func testTool() catalog.Tool {
	return catalog.Tool{
		Name: "demo", Repo: "acme/demo", Binaries: []string{"demo"},
		Asset: "demo_{{.Version}}_{{.OS}}_{{.Arch}}.tar.gz",
		URL:   "SRV/dl/{{.Tag}}/{{.Asset}}", Archive: "tar.gz", BinPath: "demo",
		Checksum: catalog.Checksum{File: "checksums.txt"},
	}
}

// newSrv serves the asset and a sums file; sumOf decides the advertised hash.
func newSrv(t *testing.T, archive []byte, sumOf func([]byte) string) (*httptest.Server, catalog.Tool, Source) {
	t.Helper()
	mux := http.NewServeMux()
	var srv *httptest.Server
	mux.HandleFunc("/dl/v1.2.3/demo_1.2.3_linux_amd64.tar.gz", func(w http.ResponseWriter, r *http.Request) {
		if _, err := w.Write(archive); err != nil {
			t.Error(err)
		}
	})
	mux.HandleFunc("/acme/demo/releases/download/v1.2.3/checksums.txt", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "%s  other.tgz\n%s  demo_1.2.3_linux_amd64.tar.gz\n", "0000000000000000000000000000000000000000000000000000000000000000", sumOf(archive))
	})
	srv = httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	tool := testTool()
	tool.URL = srv.URL + "/dl/{{.Tag}}/{{.Asset}}"
	// route the github.com sums URL to the test server
	hc := &http.Client{Transport: rewrite{srv.URL, srv.Client().Transport}}
	return srv, tool, New(&github.Client{}, hc)
}

type rewrite struct {
	base string
	rt   http.RoundTripper
}

func (r rewrite) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Host == "github.com" {
		u := *req.URL
		b, _ := http.NewRequest("GET", r.base, nil)
		u.Scheme, u.Host = b.URL.Scheme, b.URL.Host
		req = req.Clone(req.Context())
		req.URL = &u
	}
	return r.rt.RoundTrip(req)
}

func realSum(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

func TestSourceFetchHappyPath(t *testing.T) {
	_, tool, s := newSrv(t, makeTarGz(t, "demo", "BINARY"), realSum)
	dest := t.TempDir()
	err := s.Fetch(context.Background(), tool, mustV(t, "1.2.3"), catalog.Target{OS: "linux", Arch: "amd64"}, dest, nil)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dest, "demo")
	fi, err := os.Stat(p)
	if err != nil || fi.Mode().Perm()&0o111 == 0 {
		t.Fatalf("binary missing or not executable: %v %v", fi, err)
	}
	if b, _ := os.ReadFile(p); string(b) != "BINARY" {
		t.Fatalf("content %q", b)
	}
	if ents, _ := os.ReadDir(dest); len(ents) != 1 {
		t.Fatalf("destDir should only hold the binary, has %d entries", len(ents))
	}
}

func TestSourceFetchBadChecksum(t *testing.T) {
	_, tool, s := newSrv(t, makeTarGz(t, "demo", "BINARY"), func([]byte) string {
		return "1111111111111111111111111111111111111111111111111111111111111111"
	})
	dest := t.TempDir()
	err := s.Fetch(context.Background(), tool, mustV(t, "1.2.3"), catalog.Target{OS: "linux", Arch: "amd64"}, dest, nil)
	if !errors.Is(err, fetch.ErrChecksumMismatch) {
		t.Fatalf("want ErrChecksumMismatch, got %v", err)
	}
	if ents, _ := os.ReadDir(dest); len(ents) != 0 {
		t.Fatalf("destDir must be empty, has %d entries", len(ents))
	}
}

func TestVersionsFromGitHub(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[{"tag_name":"v1.0.0"},{"tag_name":"v1.1.0"},{"tag_name":"v2.0.0-rc.1","prerelease":true}]`)
	}))
	defer api.Close()
	s := New(&github.Client{BaseURL: api.URL}, http.DefaultClient)
	vs, err := s.Versions(context.Background(), catalog.Tool{Repo: "acme/demo"})
	if err != nil || len(vs) != 3 || vs[0].String() != "2.0.0-rc.1" || vs[2].String() != "1.0.0" {
		t.Fatalf("got %v, %v", vs, err)
	}
}

func TestSourceFetchReportsProgress(t *testing.T) {
	archive := makeTarGz(t, "demo", "BINARY")
	_, tool, s := newSrv(t, archive, realSum)
	var last [2]int64
	calls := 0
	err := s.Fetch(context.Background(), tool, mustV(t, "1.2.3"), catalog.Target{OS: "linux", Arch: "amd64"}, t.TempDir(),
		func(done, total int64) { calls++; last = [2]int64{done, total} })
	if err != nil {
		t.Fatal(err)
	}
	if n := int64(len(archive)); calls == 0 || last != [2]int64{n, n} {
		t.Fatalf("calls=%d last=%v, want done=total=%d", calls, last, n)
	}
}

func TestCachedVersions(t *testing.T) {
	cache := t.TempDir()
	if vs := CachedVersions(cache, catalog.Tool{Repo: "acme/demo"}); vs != nil {
		t.Fatalf("no cache: %v", vs)
	}
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"e"`)
		fmt.Fprint(w, `[{"tag_name":"v1.0.0"},{"tag_name":"v1.1.0"},{"tag_name":"other/v9.0.0"}]`)
	}))
	defer api.Close()
	s := New(&github.Client{BaseURL: api.URL, CacheDir: cache}, http.DefaultClient)
	if _, err := s.Versions(context.Background(), catalog.Tool{Repo: "acme/demo"}); err != nil {
		t.Fatal(err)
	}
	api.Close()
	vs := CachedVersions(cache, catalog.Tool{Repo: "acme/demo"})
	if len(vs) != 2 || vs[0].String() != "1.1.0" || vs[1].String() != "1.0.0" {
		t.Fatalf("got %v", vs)
	}
}

// Release dates reach the version list, keyed by version, and the cache.
func TestVersionsDated(t *testing.T) {
	cache := t.TempDir()
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"e"`)
		fmt.Fprint(w, `[{"tag_name":"v1.36.7","published_at":"2026-11-25T10:00:00Z"},{"tag_name":"v1.35.0"}]`)
	}))
	defer api.Close()
	s := New(&github.Client{BaseURL: api.URL, CacheDir: cache}, http.DefaultClient)
	ds, ok := s.(Dated)
	if !ok {
		t.Fatal("source has no release dates")
	}
	vs, dates, err := ds.VersionsDated(context.Background(), catalog.Tool{Repo: "acme/demo"})
	want := time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)
	if err != nil || len(vs) != 2 || !dates[mustV(t, "1.36.7")].Equal(want) || len(dates) != 1 {
		t.Fatalf("got %v %v %v", vs, dates, err)
	}
	if got := CachedDates(cache, catalog.Tool{Repo: "acme/demo"}); !got[mustV(t, "1.36.7")].Equal(want) || len(got) != 1 {
		t.Fatalf("cached dates %v", got)
	}
}
