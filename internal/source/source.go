// Package source turns catalog tools into version lists and verified binaries.
package source

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/Andr0id88/dittybag/internal/catalog"
	"github.com/Andr0id88/dittybag/internal/fetch"
	"github.com/Andr0id88/dittybag/internal/github"
	"github.com/Andr0id88/dittybag/internal/version"
)

// Source lists and fetches tool versions.
type Source interface {
	Versions(ctx context.Context, t catalog.Tool) ([]version.V, error)
	// Fetch downloads, verifies and extracts v of t for tg, leaving each of
	// t.Binaries in destDir. onProgress, if set, follows the download as
	// fetch.Download describes.
	Fetch(ctx context.Context, t catalog.Tool, v version.V, tg catalog.Target, destDir string, onProgress func(done, total int64)) error
}

type src struct {
	gh *github.Client
	hc *http.Client
}

// New returns a Source backed by GitHub releases and hc for downloads.
func New(gh *github.Client, hc *http.Client) Source { return &src{gh: gh, hc: hc} }

// versionsFrom keeps releases whose tag matches tagPrefix, parses them and
// returns them newest first. Unparsable tags are skipped.
func versionsFrom(releases []github.Release, tagPrefix string) []version.V {
	var out []version.V
	for _, r := range releases {
		if r.Draft {
			continue
		}
		if tagPrefix != "" {
			if !strings.HasPrefix(r.Tag, tagPrefix) {
				continue
			}
		} else if strings.Contains(r.Tag, "/") {
			continue
		}
		v, err := version.Parse(r.Tag)
		if err != nil {
			continue
		}
		out = append(out, v)
	}
	version.Sort(out)
	return out
}

// CachedVersions lists t's versions, newest first, from the release cache
// that Versions fills under cacheDir; it never touches the network. It is
// nil when nothing is cached.
func CachedVersions(cacheDir string, t catalog.Tool) []version.V {
	rels, ok := github.CachedReleases(cacheDir, t.Repo)
	if !ok {
		return nil
	}
	return versionsFrom(rels, t.TagPrefix)
}

func (s *src) Versions(ctx context.Context, t catalog.Tool) ([]version.V, error) {
	rels, err := s.gh.Releases(ctx, t.Repo)
	if err != nil {
		return nil, err
	}
	return versionsFrom(rels, t.TagPrefix), nil
}

func (s *src) Fetch(ctx context.Context, t catalog.Tool, v version.V, tg catalog.Target, destDir string, onProgress func(done, total int64)) error {
	tag := t.TagPrefix + "v" + v.String()
	r, err := t.Render(tag, tg)
	if err != nil {
		return err
	}
	dl, err := fetch.Download(ctx, s.hc, r.URL, destDir, onProgress)
	if err != nil {
		return err
	}
	defer os.Remove(dl)
	want, err := fetch.ExpectedSum(ctx, s.hc, r)
	if err != nil {
		return err
	}
	if err := fetch.Verify(dl, want); err != nil {
		return fmt.Errorf("%s %s: %w", t.Name, v, err)
	}
	for _, bin := range t.Binaries {
		entry := r.BinPath
		if len(t.Binaries) > 1 && entry != "" {
			entry = path.Join(path.Dir(entry), bin)
		}
		if err := fetch.Extract(dl, t.Archive, entry, filepath.Join(destDir, bin)); err != nil {
			return fmt.Errorf("%s: %w", t.Name, err)
		}
	}
	return nil
}
