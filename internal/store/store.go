// Package store keeps several versions of each CLI side by side and manages
// the symlinks in the bin dir. It never overwrites a file it does not own.
package store

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"

	"github.com/Andr0id88/dittybag/internal/catalog"
	"github.com/Andr0id88/dittybag/internal/paths"
	"github.com/Andr0id88/dittybag/internal/source"
	"github.com/Andr0id88/dittybag/internal/version"
)

var (
	// ErrUnmanaged means a path in the bin dir exists and dittybag does not own it.
	ErrUnmanaged = errors.New("path exists and is not managed by dittybag")
	// ErrActive means the version is the active one and cannot be removed.
	ErrActive = errors.New("version is active")
)

// Store manages installed versions and bin-dir links.
type Store struct{ P paths.Paths }

func (s Store) toolsDir() string { return filepath.Join(s.P.Data, "tools") }

// Installed lists installed versions of tool, newest first.
func (s Store) Installed(tool string) ([]version.V, error) {
	ents, err := os.ReadDir(filepath.Join(s.toolsDir(), tool))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []version.V
	for _, e := range ents {
		if !e.IsDir() || strings.Contains(e.Name(), ".partial-") {
			continue
		}
		v, err := version.Parse(e.Name())
		if err != nil || v.String() != e.Name() {
			continue
		}
		out = append(out, v)
	}
	version.Sort(out)
	return out, nil
}

// Install downloads v (see Download), then ensures the versioned links exist.
func (s Store) Install(ctx context.Context, src source.Source, t catalog.Tool, v version.V, tg catalog.Target, onProgress func(done, total int64)) error {
	if err := s.Download(ctx, src, t, v, tg, onProgress); err != nil {
		return err
	}
	return s.linkVersioned(t, v)
}

// Download fetches v into a private staging dir and moves it into the tools
// dir only on success. It never touches the bin dir, so it is safe to run
// ahead of the plan and for several tools at once. An existing version dir
// is left alone.
func (s Store) Download(ctx context.Context, src source.Source, t catalog.Tool, v version.V, tg catalog.Target, onProgress func(done, total int64)) error {
	dir := s.P.ToolDir(t.Name, v.String())
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		return s.fetchInto(ctx, src, t, v, tg, dir, onProgress)
	} else if err != nil {
		return err
	}
	return nil
}

// HasVersion reports whether the version dir of v exists.
func (s Store) HasVersion(t catalog.Tool, v version.V) (bool, error) {
	_, err := os.Stat(s.P.ToolDir(t.Name, v.String()))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func (s Store) fetchInto(ctx context.Context, src source.Source, t catalog.Tool, v version.V, tg catalog.Target, dir string, onProgress func(done, total int64)) error {
	stage, err := s.P.TempDir(t.Name + "-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	if err := src.Fetch(ctx, t, v, tg, stage, onProgress); err != nil {
		return fmt.Errorf("fetch %s %s: %w", t.Name, v, err)
	}
	for _, b := range t.Binaries {
		if _, err := os.Stat(filepath.Join(stage, b)); err != nil {
			return fmt.Errorf("fetch %s %s: missing %s: %w", t.Name, v, b, err)
		}
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return err
	}
	err = os.Rename(stage, dir)
	if errors.Is(err, syscall.EXDEV) {
		err = installByCopy(stage, dir)
	}
	return err
}

// installByCopy copies src into a sibling partial dir of dest, then renames it
// into place. The partial dir is removed on failure.
func installByCopy(src, dest string) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	partial, err := os.MkdirTemp(filepath.Dir(dest), filepath.Base(dest)+".partial-")
	if err != nil {
		return err
	}
	if err := copyDir(src, partial); err != nil {
		os.RemoveAll(partial)
		return err
	}
	if err := os.Rename(partial, dest); err != nil {
		os.RemoveAll(partial)
		return err
	}
	return nil
}

func copyDir(src, dst string) error {
	if err := os.Chmod(dst, 0o755); err != nil {
		return err
	}
	ents, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, e := range ents {
		from, to := filepath.Join(src, e.Name()), filepath.Join(dst, e.Name())
		if e.IsDir() {
			if err := os.Mkdir(to, 0o755); err != nil {
				return err
			}
			if err := copyDir(from, to); err != nil {
				return err
			}
			continue
		}
		if !e.Type().IsRegular() {
			continue
		}
		if err := copyFile(from, to); err != nil {
			return err
		}
	}
	return nil
}

func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	fi, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, fi.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Chmod(to, fi.Mode().Perm())
}

func (s Store) linkVersioned(t catalog.Tool, v version.V) error {
	if err := os.MkdirAll(s.P.Bin, 0o755); err != nil {
		return err
	}
	for _, b := range t.Binaries {
		link := filepath.Join(s.P.Bin, b+"-"+v.Dashed())
		if err := s.replaceLink(s.P.ToolDir(t.Name, v.String())+"/"+b, link); err != nil {
			return err
		}
	}
	return nil
}

// replaceLink points link at target atomically, refusing to touch a path that
// exists and is not owned.
func (s Store) replaceLink(target, link string) error {
	if _, err := os.Lstat(link); err == nil {
		if !s.Owned(link) {
			return fmt.Errorf("%s: %w", link, ErrUnmanaged)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	tmp := link + ".dittybag-tmp"
	if err := os.Remove(tmp); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.Symlink(target, tmp); err != nil {
		return err
	}
	if err := os.Rename(tmp, link); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// Owned reports whether path is a symlink whose target lies inside the tools dir.
func (s Store) Owned(path string) bool {
	_, _, ok := s.ownedTarget(path)
	return ok
}

// Managed reports whether path is dittybag's: an owned link, or any path
// that resolves into the tools dir (a user's symlink to a managed link).
func (s Store) Managed(path string) bool {
	if s.Owned(path) {
		return true
	}
	rp, err := filepath.EvalSymlinks(path)
	if err != nil {
		return false
	}
	return within(rp, filepath.Clean(s.toolsDir())) || within(rp, s.evalToolsDir())
}

// ownedTarget returns the tools root and the link target of path, in matching
// forms, when path is a symlink into the tools dir. The target is compared
// lexically against the tools dir and its resolved form, then with its parent
// dir resolved against the resolved tools dir: on macOS /var is a symlink to
// /private/var, so one side may carry the prefix and the other not. Only
// directories are resolved, never the target file itself, so a link through
// a foreign symlink file is not owned; a target whose directory is not
// physically inside the tools dir is never owned.
func (s Store) ownedTarget(path string) (root, target string, ok bool) {
	fi, err := os.Lstat(path)
	if err != nil || fi.Mode()&os.ModeSymlink == 0 {
		return "", "", false
	}
	target, err = os.Readlink(path)
	if err != nil {
		return "", "", false
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(path), target)
	}
	target = filepath.Clean(target)
	lexical, resolved := filepath.Clean(s.toolsDir()), s.evalToolsDir()
	for _, r := range []string{lexical, resolved} {
		if within(target, r) {
			return r, target, true
		}
	}
	if dir, err := filepath.EvalSymlinks(filepath.Dir(target)); err == nil {
		if phys := filepath.Join(dir, filepath.Base(target)); within(phys, resolved) {
			return resolved, phys, true
		}
	}
	return "", "", false
}

// within reports whether p is strictly below root; both must be clean.
func within(p, root string) bool {
	return strings.HasPrefix(p, root+string(filepath.Separator))
}

// Active returns the version the bin-dir link for t's first binary points at,
// or nil when it is absent or not owned.
func (s Store) Active(t catalog.Tool) (*version.V, error) {
	if len(t.Binaries) == 0 {
		return nil, nil
	}
	root, target, ok := s.ownedTarget(filepath.Join(s.P.Bin, t.Binaries[0]))
	if !ok {
		return nil, nil
	}
	rel, err := filepath.Rel(filepath.Join(root, t.Name), target)
	if err != nil || strings.HasPrefix(rel, "..") {
		return nil, nil
	}
	v, err := version.Parse(strings.Split(rel, string(filepath.Separator))[0])
	if err != nil {
		return nil, nil
	}
	return &v, nil
}

func (s Store) evalToolsDir() string {
	if data, err := filepath.EvalSymlinks(s.P.Data); err == nil {
		return filepath.Join(data, "tools")
	}
	return s.toolsDir()
}

// Activate atomically points every binary of t in the bin dir at v.
func (s Store) Activate(t catalog.Tool, v version.V) error {
	dir := s.P.ToolDir(t.Name, v.String())
	for _, b := range t.Binaries {
		if _, err := os.Stat(filepath.Join(dir, b)); err != nil {
			return fmt.Errorf("%s %s is not installed: %w", t.Name, v, err)
		}
	}
	if err := os.MkdirAll(s.P.Bin, 0o755); err != nil {
		return err
	}
	if c := s.Conflicts(t); len(c) > 0 {
		return fmt.Errorf("%s: %w", c[0], ErrUnmanaged)
	}
	for _, b := range t.Binaries {
		if err := s.replaceLink(filepath.Join(dir, b), filepath.Join(s.P.Bin, b)); err != nil {
			return err
		}
	}
	return nil
}

// Conflicts lists paths in the bin dir that exist for t's binaries and are not owned.
func (s Store) Conflicts(t catalog.Tool) []string {
	var out []string
	for _, b := range t.Binaries {
		p := filepath.Join(s.P.Bin, b)
		if _, err := os.Lstat(p); err == nil && !s.Owned(p) {
			out = append(out, p)
		}
	}
	return out
}

// versionedSuffix matches the part of a versioned name after "<binary>-".
var versionedSuffix = regexp.MustCompile(`^\d+-\d+-\d+(-[0-9A-Za-z-]+)?$`)

// IsVersioned reports whether name is a versioned name of binary
// (talosctl-1-11-3, talosctl-1-12-0-beta-1), as the store creates them.
func IsVersioned(binary, name string) bool {
	rest, ok := strings.CutPrefix(name, binary+"-")
	return ok && versionedSuffix.MatchString(rest)
}

// VersionedConflicts lists the unowned versioned names of t's binaries in
// the bin dir (talosctl-1-11-3 from an older habit), keyed by the dashed
// version. Install of that version cannot link over them.
func (s Store) VersionedConflicts(t catalog.Tool) map[string][]string {
	ents, err := os.ReadDir(s.P.Bin)
	if err != nil {
		return nil
	}
	var out map[string][]string
	for _, e := range ents {
		for _, b := range t.Binaries {
			rest, ok := strings.CutPrefix(e.Name(), b+"-")
			if !ok || !versionedSuffix.MatchString(rest) {
				continue
			}
			if p := filepath.Join(s.P.Bin, e.Name()); !s.Owned(p) {
				if out == nil {
					out = map[string][]string{}
				}
				out[rest] = append(out[rest], p)
			}
		}
	}
	return out
}

// MoveAside renames path to path.pre-dittybag; it fails if that already exists.
func (s Store) MoveAside(path string) (string, error) {
	dest := path + ".pre-dittybag"
	if _, err := os.Lstat(dest); err == nil {
		return "", fmt.Errorf("%s already exists", dest)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	if err := os.Rename(path, dest); err != nil {
		return "", err
	}
	return dest, nil
}

// Deactivate removes the bin-dir links of t's binaries so the active version
// can be removed. Every path is checked first: an unowned file is refused with
// ErrUnmanaged and nothing is removed. A missing link is a no-op.
func (s Store) Deactivate(t catalog.Tool) error {
	var owned []string
	for _, b := range t.Binaries {
		p := filepath.Join(s.P.Bin, b)
		if _, err := os.Lstat(p); errors.Is(err, fs.ErrNotExist) {
			continue
		} else if err != nil {
			return err
		}
		if !s.Owned(p) {
			return fmt.Errorf("%s: %w", p, ErrUnmanaged)
		}
		owned = append(owned, p)
	}
	for _, p := range owned {
		if err := os.Remove(p); err != nil {
			return err
		}
	}
	return nil
}

// Remove deletes version v of t and its versioned links; the active version is refused.
func (s Store) Remove(t catalog.Tool, v version.V) error {
	act, err := s.Active(t)
	if err != nil {
		return err
	}
	if act != nil && *act == v {
		return fmt.Errorf("%s %s: %w", t.Name, v, ErrActive)
	}
	for _, b := range t.Binaries {
		link := filepath.Join(s.P.Bin, b+"-"+v.Dashed())
		if s.Owned(link) {
			if err := os.Remove(link); err != nil {
				return err
			}
		}
	}
	dir := s.P.ToolDir(t.Name, v.String())
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	// Drop the tool's directory once its last version is gone.
	parent := filepath.Dir(dir)
	if entries, err := os.ReadDir(parent); err == nil && len(entries) == 0 {
		return os.Remove(parent)
	}
	return nil
}

// CleanupCandidates returns installed versions that may be removed: everything
// except active, pinned and the newest version older than active. With no
// active version nothing is a candidate.
func CleanupCandidates(installed []version.V, active *version.V, pinned *version.V) []version.V {
	if active == nil {
		return nil
	}
	vs := append([]version.V(nil), installed...)
	version.Sort(vs)
	var keepOlder *version.V
	for i := range vs {
		if vs[i].Less(*active) {
			keepOlder = &vs[i]
			break
		}
	}
	var out []version.V
	for _, v := range vs {
		if v == *active || (pinned != nil && v == *pinned) || (keepOlder != nil && v == *keepOlder) {
			continue
		}
		out = append(out, v)
	}
	return out
}
