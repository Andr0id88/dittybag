package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Andr0id88/kgear/internal/runner"
)

type rel struct {
	TagName    string `json:"tag_name"`
	Prerelease bool   `json:"prerelease"`
	Draft      bool   `json:"draft"`
}

func newClient(srv *httptest.Server, t *testing.T) *Client {
	return &Client{BaseURL: srv.URL, HTTP: srv.Client(), CacheDir: t.TempDir()}
}

func TestReleasesPaginatesAndDropsDrafts(t *testing.T) {
	var pages []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/o/r/releases" || r.URL.Query().Get("per_page") != "100" {
			t.Errorf("bad request %s", r.URL)
		}
		p := r.URL.Query().Get("page")
		pages = append(pages, p)
		n := 100
		if p == "3" {
			n = 5
		}
		var out []rel
		for i := 0; i < n; i++ {
			out = append(out, rel{TagName: fmt.Sprintf("v%s.0.%d", p, i), Draft: i == 0, Prerelease: i == 1})
		}
		if err := json.NewEncoder(w).Encode(out); err != nil {
			t.Error(err)
		}
	}))
	defer srv.Close()
	got, err := newClient(srv, t).Releases(context.Background(), "o/r")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(pages, []string{"1", "2", "3"}) {
		t.Errorf("pages = %v", pages)
	}
	if want := 99 + 99 + 4; len(got) != want {
		t.Errorf("len = %d, want %d", len(got), want)
	}
	for _, r := range got {
		if r.Draft || strings.HasSuffix(r.Tag, ".0") {
			t.Errorf("draft %s not dropped", r.Tag)
		}
	}
	if got[0] != (Release{Tag: "v1.0.1", Prerelease: true}) {
		t.Errorf("first = %+v", got[0])
	}
}

func TestReleasesStopsEarlyAndCapsAtThreePages(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var out []rel
		for i := 0; i < 100; i++ {
			out = append(out, rel{TagName: "v1.0." + strconv.Itoa(calls*1000+i)})
		}
		if err := json.NewEncoder(w).Encode(out); err != nil {
			t.Error(err)
		}
	}))
	defer srv.Close()
	got, err := newClient(srv, t).Releases(context.Background(), "o/r")
	if err != nil {
		t.Fatal(err)
	}
	if calls != 3 || len(got) != 300 {
		t.Errorf("calls = %d, len = %d; want 3, 300", calls, len(got))
	}

	calls = 0
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if err := json.NewEncoder(w).Encode([]rel{{TagName: "v1.0.0"}}); err != nil {
			t.Error(err)
		}
	}))
	defer srv2.Close()
	if _, err := newClient(srv2, t).Releases(context.Background(), "o/r"); err != nil || calls != 1 {
		t.Errorf("short page: err = %v, calls = %d", err, calls)
	}
}

func TestReleasesUsesETag(t *testing.T) {
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		inm := r.Header.Get("If-None-Match")
		seen = append(seen, inm)
		if inm == `W/"abc"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `W/"abc"`)
		if err := json.NewEncoder(w).Encode([]rel{{TagName: "v1.2.3"}, {TagName: "v1.3.0-rc.1", Prerelease: true}}); err != nil {
			t.Error(err)
		}
	}))
	defer srv.Close()
	c := newClient(srv, t)
	first, err := c.Releases(context.Background(), "o/r")
	if err != nil {
		t.Fatal(err)
	}
	second, err := c.Releases(context.Background(), "o/r")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(first, second) || len(first) != 2 {
		t.Errorf("first = %+v, second = %+v", first, second)
	}
	if !reflect.DeepEqual(seen, []string{"", `W/"abc"`}) {
		t.Errorf("If-None-Match seen = %q", seen)
	}
	p := filepath.Join(c.CacheDir, "releases", "o_r.json")
	st, err := os.Stat(p)
	if err != nil {
		t.Fatalf("cache file: %v", err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Errorf("cache file perm = %v", st.Mode().Perm())
	}
	dst, _ := os.Stat(filepath.Dir(p))
	if dst.Mode().Perm() != 0o700 {
		t.Errorf("cache dir perm = %v", dst.Mode().Perm())
	}
	ents, _ := os.ReadDir(filepath.Dir(p))
	if len(ents) != 1 {
		t.Errorf("leftover temp files: %v", ents)
	}
}

func TestNotModifiedWithoutCacheIsError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotModified)
	}))
	defer srv.Close()
	got, err := newClient(srv, t).Releases(context.Background(), "o/r")
	if err == nil {
		t.Fatalf("want error, got %v", got)
	}
}

func TestRateLimited(t *testing.T) {
	for _, code := range []int{403, 429} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.WriteHeader(code)
		}))
		_, err := newClient(srv, t).Releases(context.Background(), "o/r")
		srv.Close()
		if !errors.Is(err, ErrRateLimited) {
			t.Errorf("%d: err = %v, want ErrRateLimited", code, err)
		}
	}
	if got := ErrRateLimited.Error(); got != "GitHub rate limit hit; set GITHUB_TOKEN or log in with gh" {
		t.Errorf("message = %q", got)
	}
}

// A secondary rate limit is a 403 with Retry-After and requests left.
func TestSecondaryRateLimitNamesToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-RateLimit-Remaining", "42")
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(403)
	}))
	defer srv.Close()
	_, err := newClient(srv, t).Releases(context.Background(), "o/r")
	if !errors.Is(err, ErrRateLimited) || !strings.Contains(err.Error(), "GITHUB_TOKEN") || !strings.Contains(err.Error(), "60") {
		t.Errorf("err = %v", err)
	}
}

func TestForbiddenWithoutRateLimitHeaderIsPlainError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-RateLimit-Remaining", "42")
		w.WriteHeader(403)
	}))
	defer srv.Close()
	_, err := newClient(srv, t).Releases(context.Background(), "o/r")
	if err == nil || errors.Is(err, ErrRateLimited) || !strings.Contains(err.Error(), "403") {
		t.Errorf("err = %v", err)
	}
}

func TestServerErrorIsError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", 500)
	}))
	defer srv.Close()
	got, err := newClient(srv, t).Releases(context.Background(), "owner/repo")
	if err == nil {
		t.Fatalf("want error, got %v", got)
	}
	if !strings.Contains(err.Error(), "500") || !strings.Contains(err.Error(), "owner/repo") {
		t.Errorf("error lacks status or repo: %v", err)
	}
}

func TestBadJSONIsError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := w.Write([]byte("<html>")); err != nil {
			t.Error(err)
		}
	}))
	defer srv.Close()
	if _, err := newClient(srv, t).Releases(context.Background(), "o/r"); err == nil {
		t.Error("want error")
	}
}

func TestBadRepoRejected(t *testing.T) {
	c := &Client{BaseURL: "http://127.0.0.1:1", CacheDir: t.TempDir()}
	for _, repo := range []string{"", "x", "../a/b", "a/b/c", "a/..", "a b/c"} {
		if _, err := c.Releases(context.Background(), repo); err == nil || !strings.Contains(err.Error(), "invalid repo") {
			t.Errorf("repo %q: err = %v", repo, err)
		}
	}
}

func TestAuthHeader(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("Authorization")
		if err := json.NewEncoder(w).Encode([]rel{}); err != nil {
			t.Error(err)
		}
	}))
	defer srv.Close()
	c := newClient(srv, t)
	c.Token = "tok123"
	if _, err := c.Releases(context.Background(), "o/r"); err != nil {
		t.Fatal(err)
	}
	if got != "Bearer tok123" {
		t.Errorf("Authorization = %q", got)
	}
	c.Token = ""
	if _, err := c.Releases(context.Background(), "o/r"); err != nil {
		t.Fatal(err)
	}
	if got != "" {
		t.Errorf("Authorization without token = %q", got)
	}
}

func TestLatestSkipsPrereleasesAndErrorsWhenNone(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewEncoder(w).Encode([]rel{{TagName: "v2.0.0-rc.1", Prerelease: true}, {TagName: "v1.9.0"}}); err != nil {
			t.Error(err)
		}
	}))
	defer srv.Close()
	got, err := newClient(srv, t).Latest(context.Background(), "o/r")
	if err != nil || got.Tag != "v1.9.0" {
		t.Errorf("Latest = %+v, %v", got, err)
	}
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewEncoder(w).Encode([]rel{{TagName: "v2.0.0-rc.1", Prerelease: true}}); err != nil {
			t.Error(err)
		}
	}))
	defer srv2.Close()
	if _, err := newClient(srv2, t).Latest(context.Background(), "o/r"); err == nil {
		t.Error("want error when only prereleases")
	}
}

func TestTokenFromOrder(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	run := func(out string, err error) *runner.Fake {
		return &runner.Fake{Results: map[string]runner.Result{"gh auth token": {Stdout: out, Err: err}}}
	}
	ctx := context.Background()
	if got := TokenFrom(ctx, env(map[string]string{"GITHUB_TOKEN": "a", "GH_TOKEN": "b"}), run("c\n", nil)); got != "a" {
		t.Errorf("GITHUB_TOKEN first: %q", got)
	}
	f := run("c\n", nil)
	if got := TokenFrom(ctx, env(map[string]string{"GH_TOKEN": "b"}), f); got != "b" {
		t.Errorf("GH_TOKEN second: %q", got)
	}
	if len(f.Calls) != 0 {
		t.Errorf("gh called despite env token: %v", f.Calls)
	}
	f = run("c\n", nil)
	if got := TokenFrom(ctx, env(nil), f); got != "c" {
		t.Errorf("gh third: %q", got)
	}
	if !reflect.DeepEqual(f.Calls, []string{"gh auth token"}) {
		t.Errorf("calls = %v", f.Calls)
	}
	if got := TokenFrom(ctx, env(nil), run("", errors.New("exec: gh not found"))); got != "" {
		t.Errorf("gh failing: %q", got)
	}
	if got := TokenFrom(ctx, env(nil), nil); got != "" {
		t.Errorf("nil runner: %q", got)
	}
}

func TestCachedReleasesReadsOnlyTheDisk(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("ETag", `W/"x"`)
		if err := json.NewEncoder(w).Encode([]rel{{TagName: "v1.2.3"}}); err != nil {
			t.Error(err)
		}
	}))
	defer srv.Close()
	c := newClient(srv, t)
	if rs, ok := CachedReleases(c.CacheDir, "o/r"); ok || rs != nil {
		t.Fatalf("empty cache: %v %v", rs, ok)
	}
	if _, err := c.Releases(context.Background(), "o/r"); err != nil {
		t.Fatal(err)
	}
	rs, ok := CachedReleases(c.CacheDir, "o/r")
	if !ok || len(rs) != 1 || rs[0].Tag != "v1.2.3" || calls != 1 {
		t.Fatalf("got %v %v, calls %d", rs, ok, calls)
	}
	if _, ok := CachedReleases(c.CacheDir, "../etc"); ok {
		t.Error("bad repo accepted")
	}
	if _, ok := CachedReleases("", "o/r"); ok {
		t.Error("no cache dir accepted")
	}
}

func TestNewestOf(t *testing.T) {
	rs := []Release{
		{Tag: "v0.1.0-rc.2", Prerelease: true},
		{Tag: "not-a-version"},
		{Tag: "v0.1.0-rc.10", Prerelease: true},
		{Tag: "v0.0.9"},
		{Tag: "v0.0.10"},
	}
	if got, ok := NewestOf(rs, false); !ok || got.Tag != "v0.0.10" {
		t.Errorf("stable: %+v %v", got, ok)
	}
	if got, ok := NewestOf(rs, true); !ok || got.Tag != "v0.1.0-rc.10" {
		t.Errorf("with prereleases: %+v %v", got, ok)
	}
	// A tag with a prerelease suffix counts as one even when GitHub's flag
	// says otherwise.
	if got, ok := NewestOf([]Release{{Tag: "v1.0.0-rc.1"}}, false); ok {
		t.Errorf("unflagged prerelease tag taken as stable: %+v", got)
	}
	if _, ok := NewestOf([]Release{{Tag: "v1.0.0-rc.1", Prerelease: true}}, false); ok {
		t.Error("only prereleases: want none stable")
	}
	if _, ok := NewestOf(nil, true); ok {
		t.Error("no releases: want none")
	}
}

// The release date comes through, also from a cache revalidated with 304.
func TestReleasesCarryPublishedAt(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("If-None-Match") == `"d"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"d"`)
		fmt.Fprint(w, `[{"tag_name":"v1.36.7","published_at":"2026-11-25T10:00:00Z"},{"tag_name":"v1.0.0","published_at":null}]`)
	}))
	defer srv.Close()
	c := newClient(srv, t)
	want := time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)
	for i := range 2 {
		got, err := c.Releases(context.Background(), "o/r")
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 2 || !got[0].PublishedAt.Equal(want) || !got[1].PublishedAt.IsZero() {
			t.Fatalf("call %d: %+v", i, got)
		}
	}
	if rs, ok := CachedReleases(c.CacheDir, "o/r"); !ok || !rs[0].PublishedAt.Equal(want) {
		t.Fatalf("cached: %+v %v", rs, ok)
	}
}

// A cache written before dates were kept is not revalidated: a 304 would
// keep the releases without dates forever.
func TestOldCacheWithoutDatesIsRefetched(t *testing.T) {
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Header.Get("If-None-Match"))
		if r.Header.Get("If-None-Match") != "" {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"new"`)
		fmt.Fprint(w, `[{"tag_name":"v1.2.3","published_at":"2026-11-25T10:00:00Z"}]`)
	}))
	defer srv.Close()
	c := newClient(srv, t)
	p := filepath.Join(c.CacheDir, "releases", "o_r.json")
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(`{"etag":"\"old\"","releases":[{"Tag":"v1.2.3"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := c.Releases(context.Background(), "o/r")
	if err != nil || len(got) != 1 || got[0].PublishedAt.IsZero() {
		t.Fatalf("got %+v, %v", got, err)
	}
	if !reflect.DeepEqual(seen, []string{""}) {
		t.Fatalf("If-None-Match seen = %q", seen)
	}
}
