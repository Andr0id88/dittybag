// Package selfupdate replaces the running dittybag binary with the latest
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

	"github.com/Andr0id88/dittybag/internal/catalog"
	"github.com/Andr0id88/dittybag/internal/fetch"
	"github.com/Andr0id88/dittybag/internal/github"
	"github.com/Andr0id88/dittybag/internal/paths"
	"github.com/Andr0id88/dittybag/internal/version"
)

const (
	repo = "Andr0id88/dittybag"
	// DefaultDownloadBase is where release assets live; tests pass their own.
	DefaultDownloadBase = "https://github.com/" + repo + "/releases/download"
)

// ErrDevBuild means the running binary has no release version to compare.
var ErrDevBuild = errors.New("development build; reinstall with install.sh")

// Update installs the latest release over exe when it is newer than current
// and returns its version; "" with a nil error means already up to date. A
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
	rel, err := gh.Latest(ctx, repo)
	if err != nil {
		return "", err
	}
	latest, err := version.Parse(rel.Tag)
	if err != nil {
		return "", fmt.Errorf("latest release tag: %w", err)
	}
	if cerr == nil && !cur.Less(latest) {
		return "", nil
	}

	asset := fmt.Sprintf("dittybag_%s_%s_%s.tar.gz", latest, tg.OS, tg.Arch)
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
	staged := filepath.Join(tmp, "dittybag")
	if err := fetch.Extract(archive, "tar.gz", "dittybag", staged); err != nil {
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
