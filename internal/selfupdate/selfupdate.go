// Package selfupdate replaces the running kgear binary with the latest
// release, after verifying its sha256 against the release's checksums.txt.
package selfupdate

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"syscall"

	"github.com/Andr0id88/kgear/internal/catalog"
	"github.com/Andr0id88/kgear/internal/fetch"
	"github.com/Andr0id88/kgear/internal/github"
	"github.com/Andr0id88/kgear/internal/paths"
	"github.com/Andr0id88/kgear/internal/version"
)

const (
	repo = "Andr0id88/kgear"
	// DefaultDownloadBase is where release assets live; tests pass their own.
	DefaultDownloadBase = "https://github.com/" + repo + "/releases/download"
)

// ErrNoRelease means nothing has been published to update to.
var ErrNoRelease = errors.New("no kgear release has been published yet (see https://github.com/" + repo + "/releases)")

// ErrDevBuild means the running binary has no release version to compare.
var ErrDevBuild = errors.New("development build; reinstall with install.sh")

// Update installs the newest release over exe when it is newer than current
// and returns its version; "" with a nil error means already up to date. A
// stable current version considers stable releases only; a prerelease one
// considers prereleases too, so an rc reaches the next rc or the release. A
// current version that is empty, "(devel)" or unparseable is refused unless
// force is set. downloadBase "" means DefaultDownloadBase; assets are fetched
// from <downloadBase>/<tag>/<asset>. Nothing replaces exe unless the archive
// matched its published checksum.
func Update(ctx context.Context, gh *github.Client, hc *http.Client, p paths.Paths, current, exe string, tg catalog.Target, force bool, downloadBase string) (newVersion string, err error) {
	if downloadBase == "" {
		downloadBase = DefaultDownloadBase
	}
	cur, cerr := version.Parse(current)
	if cerr != nil && !force {
		return "", ErrDevBuild
	}
	rs, err := gh.Releases(ctx, repo)
	if err != nil {
		return "", err
	}
	if len(rs) == 0 {
		return "", ErrNoRelease
	}
	// A prerelease build follows prereleases to the next stable release; a
	// stable build never moves to a prerelease. A forced development build
	// takes the newest stable release, else the newest prerelease.
	rel, ok := github.NewestOf(rs, cerr == nil && cur.IsPre())
	if !ok && cerr != nil {
		rel, ok = github.NewestOf(rs, true)
	}
	if !ok {
		if cerr == nil && !cur.IsPre() {
			return "", nil // only prereleases are published: none is for a stable build
		}
		return "", fmt.Errorf("no release of %s has a version tag", repo)
	}
	latest, err := version.Parse(rel.Tag)
	if err != nil {
		return "", fmt.Errorf("latest release tag: %w", err)
	}
	if cerr == nil && !cur.Less(latest) {
		return "", nil
	}

	asset := fmt.Sprintf("kgear_%s_%s_%s.tar.gz", latest, tg.OS, tg.Arch)
	base := downloadBase + "/" + rel.Tag + "/"
	tmp, err := p.TempDir("selfupdate-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)

	archive, err := fetch.Download(ctx, hc, base+asset, tmp, nil)
	if err != nil {
		return "", err
	}
	want, err := fetch.ExpectedSum(ctx, hc, catalog.Rendered{AssetName: asset, SumURL: base + "checksums.txt", SumIsFile: true})
	if err != nil {
		return "", err
	}
	if err := fetch.Verify(archive, want); err != nil {
		return "", fmt.Errorf("%s: %w", asset, err)
	}
	staged := filepath.Join(tmp, "kgear")
	if err := fetch.Extract(archive, "tar.gz", "kgear", staged); err != nil {
		return "", err
	}
	if err := replace(staged, exe); err != nil {
		return "", err
	}
	return latest.String(), nil
}

// replace copies src next to exe as <exe>.new and renames it over exe. The
// rename is atomic, so exe is either the old or the new binary.
func replace(src, exe string) error {
	nw := exe + ".new"
	os.Remove(nw)
	out, err := os.OpenFile(nw, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o755)
	if err != nil {
		if errors.Is(err, fs.ErrPermission) || errors.Is(err, syscall.EROFS) {
			return fmt.Errorf("cannot write next to %s (%v); re-run install.sh to update", exe, err)
		}
		return err
	}
	in, err := os.Open(src)
	if err == nil {
		_, err = io.Copy(out, in)
		in.Close()
	}
	if err == nil {
		err = out.Sync()
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(nw, 0o755) // OpenFile's mode is subject to umask
	}
	if err == nil {
		err = os.Rename(nw, exe)
	}
	if err == nil {
		if d, derr := os.Open(filepath.Dir(exe)); derr == nil {
			_ = d.Sync() // best effort: persist the rename
			d.Close()
		}
	}
	if err != nil {
		os.Remove(nw)
		return fmt.Errorf("replace %s: %w", exe, err)
	}
	return nil
}
