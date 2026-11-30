// Package github lists releases of a GitHub repository.
package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/Andr0id88/kgear/internal/runner"
	"github.com/Andr0id88/kgear/internal/version"
)

// Release is one published release.
type Release struct {
	Tag        string
	Prerelease bool
	Draft      bool
	// PublishedAt is when the release was published; zero when unknown.
	PublishedAt time.Time `json:",omitzero"`
}

// ErrRateLimited is returned when GitHub refuses a request because the
// rate limit is exhausted.
var ErrRateLimited = errors.New("GitHub rate limit hit; set GITHUB_TOKEN or log in with gh")

// TokenFrom returns GITHUB_TOKEN, else GH_TOKEN, else the output of
// `gh auth token`, else "". Running unauthenticated is a valid mode, so a
// missing gh or a failing `gh auth token` yields "" rather than an error.
func TokenFrom(ctx context.Context, getenv func(string) string, r runner.Runner) string {
	for _, k := range []string{"GITHUB_TOKEN", "GH_TOKEN"} {
		if v := strings.TrimSpace(getenv(k)); v != "" {
			return v
		}
	}
	if r == nil {
		return ""
	}
	out, _, err := r.Run(ctx, nil, "gh", "auth", "token")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// Client talks to the GitHub REST API.
type Client struct {
	BaseURL  string       // default https://api.github.com
	HTTP     *http.Client // default: 30s timeout
	Token    string       // optional bearer token
	CacheDir string       // ETag cache root; empty disables caching
}

const (
	defaultBase = "https://api.github.com"
	perPage     = 100
	maxPages    = 3
)

var repoRE = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)

type apiRelease struct {
	TagName    string `json:"tag_name"`
	Prerelease bool   `json:"prerelease"`
	Draft      bool   `json:"draft"`
	// PublishedAt is null for drafts; a null leaves it zero.
	PublishedAt time.Time `json:"published_at"`
}

// cacheSchema is the cache entry layout. Entries from before release dates
// were kept have none; they are not revalidated, since a 304 would keep
// the releases without dates.
const cacheSchema = 2

type cacheEntry struct {
	Schema   int       `json:"schema,omitempty"`
	ETag     string    `json:"etag"`
	Releases []Release `json:"releases"`
}

func (c *Client) base() string {
	if c.BaseURL != "" {
		return strings.TrimRight(c.BaseURL, "/")
	}
	return defaultBase
}

func (c *Client) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 30 * time.Second}
}

func (c *Client) cachePath(repo string) string {
	if c.CacheDir == "" {
		return ""
	}
	return filepath.Join(c.CacheDir, "releases", strings.ReplaceAll(repo, "/", "_")+".json")
}

func (c *Client) loadCache(repo string) (cacheEntry, bool) {
	p := c.cachePath(repo)
	if p == "" {
		return cacheEntry{}, false
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return cacheEntry{}, false
	}
	var e cacheEntry
	if json.Unmarshal(b, &e) != nil || e.ETag == "" {
		return cacheEntry{}, false
	}
	return e, true
}

// CachedReleases returns the release list Releases last stored for repo
// under cacheDir, without any network access. ok is false when there is no
// usable cache entry.
func CachedReleases(cacheDir, repo string) (releases []Release, ok bool) {
	if cacheDir == "" || !repoRE.MatchString(repo) || strings.Contains(repo, "..") {
		return nil, false
	}
	e, ok := (&Client{CacheDir: cacheDir}).loadCache(repo)
	if !ok {
		return nil, false
	}
	return e.Releases, true
}

// saveCache writes atomically (tmp + rename). Failure only loses the cache.
func (c *Client) saveCache(repo string, e cacheEntry) {
	p := c.cachePath(repo)
	if p == "" {
		return
	}
	dir := filepath.Dir(p)
	if os.MkdirAll(dir, 0o700) != nil {
		return
	}
	b, err := json.Marshal(e)
	if err != nil {
		return
	}
	f, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return
	}
	tmp := f.Name()
	_, werr := f.Write(b)
	cerr := f.Close()
	if werr != nil || cerr != nil || os.Chmod(tmp, 0o600) != nil || os.Rename(tmp, p) != nil {
		os.Remove(tmp)
	}
}

// Releases lists non-draft releases, newest first as GitHub orders them. It
// fetches at most 3 pages of 100 and stops at the first short page. The
// first page is revalidated with a cached ETag; a 304 returns the cached list.
func (c *Client) Releases(ctx context.Context, repo string) ([]Release, error) {
	if !repoRE.MatchString(repo) || strings.Contains(repo, "..") {
		return nil, fmt.Errorf("invalid repo %q: want owner/name", repo)
	}
	cached, haveCache := c.loadCache(repo)
	haveCache = haveCache && cached.Schema >= cacheSchema
	var all []Release
	etag := ""
	for page := 1; page <= maxPages; page++ {
		u := fmt.Sprintf("%s/repos/%s/releases?per_page=%d&page=%d", c.base(), repo, perPage, page)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return nil, fmt.Errorf("github %s: %w", repo, err)
		}
		req.Header.Set("Accept", "application/vnd.github+json")
		req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
		req.Header.Set("User-Agent", "kgear")
		if c.Token != "" {
			req.Header.Set("Authorization", "Bearer "+c.Token)
		}
		if page == 1 && haveCache {
			req.Header.Set("If-None-Match", cached.ETag)
		}
		resp, err := c.httpClient().Do(req)
		if err != nil {
			return nil, fmt.Errorf("github %s: %w", repo, err)
		}
		body, rerr := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
		resp.Body.Close()
		switch {
		case resp.StatusCode == http.StatusNotModified:
			if page == 1 && haveCache {
				return cached.Releases, nil
			}
			return nil, fmt.Errorf("github %s: unexpected 304 Not Modified on page %d", repo, page)
		case resp.StatusCode == http.StatusTooManyRequests,
			resp.StatusCode == http.StatusForbidden && resp.Header.Get("X-RateLimit-Remaining") == "0":
			return nil, ErrRateLimited
		case resp.StatusCode == http.StatusForbidden && resp.Header.Get("Retry-After") != "":
			// A secondary rate limit: requests remain, but not right now.
			return nil, fmt.Errorf("github %s: retry after %ss: %w", repo, resp.Header.Get("Retry-After"), ErrRateLimited)
		case resp.StatusCode < 200 || resp.StatusCode > 299:
			return nil, fmt.Errorf("github %s: HTTP %d %s", repo, resp.StatusCode, http.StatusText(resp.StatusCode))
		}
		if rerr != nil {
			return nil, fmt.Errorf("github %s: read body: %w", repo, rerr)
		}
		var items []apiRelease
		if err := json.Unmarshal(body, &items); err != nil {
			return nil, fmt.Errorf("github %s: decode releases: %w", repo, err)
		}
		if page == 1 {
			etag = resp.Header.Get("ETag")
		}
		for _, it := range items {
			if it.Draft {
				continue
			}
			all = append(all, Release{Tag: it.TagName, Prerelease: it.Prerelease, PublishedAt: it.PublishedAt})
		}
		if len(items) < perPage {
			break
		}
	}
	if etag != "" {
		c.saveCache(repo, cacheEntry{Schema: cacheSchema, ETag: etag, Releases: all})
	}
	return all, nil
}

// Latest returns the first non-prerelease release in GitHub's order.
func (c *Client) Latest(ctx context.Context, repo string) (Release, error) {
	rs, err := c.Releases(ctx, repo)
	if err != nil {
		return Release{}, err
	}
	for _, r := range rs {
		if !r.Prerelease {
			return r, nil
		}
	}
	return Release{}, fmt.Errorf("github %s: no stable release found", repo)
}

// NewestOf returns the release with the highest version in rs, by semver
// rather than GitHub's order. Tags that are not versions are skipped, and
// prereleases (by flag or by tag) unless includePre. ok is false when
// nothing qualifies.
func NewestOf(rs []Release, includePre bool) (newest Release, ok bool) {
	var best version.V
	for _, r := range rs {
		v, err := version.Parse(r.Tag)
		if err != nil || (!includePre && (r.Prerelease || v.IsPre())) {
			continue
		}
		if !ok || best.Less(v) {
			newest, best, ok = r, v, true
		}
	}
	return newest, ok
}
