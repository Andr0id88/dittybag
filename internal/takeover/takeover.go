// Package takeover plans the move from system copies of a tool (a manual
// install in /usr/local/bin, a distro package) to dittybag's managed copy.
// It only plans and prints: dittybag never runs sudo or removes a file it
// does not own, so the user copies the printed commands.
package takeover

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"syscall"

	"github.com/Andr0id88/dittybag/internal/catalog"
	"github.com/Andr0id88/dittybag/internal/config"
	"github.com/Andr0id88/dittybag/internal/store"
)

// Owner is what installed a file. Remove is the command prefix that
// uninstalls Package ("sudo dnf remove", "brew uninstall"); the zero Owner
// means no package manager owns the file.
type Owner struct {
	Remove  string
	Package string
}

// OwnerFunc reports what owns path. An error means the owner is unknown.
type OwnerFunc func(ctx context.Context, path string) (Owner, error)

// Env is everything a plan reads.
type Env struct {
	Path  string // the process's $PATH
	Home  string
	Bin   string // the configured bin dir
	Shell string // $SHELL
	GOOS  string

	Store   store.Store
	Catalog *catalog.Catalog
	Config  *config.Config

	// Owner probes a file's package; nil treats every file as unowned.
	Owner OwnerFunc
	// Writable reports whether the user can delete files in dir; nil
	// checks write access to dir.
	Writable func(dir string) bool
}

// Copy is one file that shadows, or used to stand in for, a managed tool.
type Copy struct {
	Path  string
	Tool  string
	Owner Owner
	// Unknown is set when the owner probe failed.
	Unknown bool
}

// PathStep is the PATH change still needed after the removals.
type PathStep struct {
	// NotOnPath is set when the bin dir is not on PATH at all.
	NotOnPath bool
	// Elsewhere says, per binary, where PATH would still resolve it.
	Elsewhere []string
	// Missing lists binaries PATH would not find at all.
	Missing []string
}

// Plan is what the user has to run.
type Plan struct {
	Bin      string
	Home     string
	Shell    string
	GOOS     string
	Copies   []Copy
	PathStep *PathStep
	Writable func(dir string) bool
}

// Empty reports whether there is nothing to do.
func (p Plan) Empty() bool { return len(p.Copies) == 0 && p.PathStep == nil }

// Find lists the copies and the PATH step without probing owners: it only
// reads directories, so it is cheap enough for the TUI.
func Find(env Env) (Plan, error) {
	p := Plan{Bin: env.Bin, Home: env.Home, Shell: env.Shell, GOOS: env.GOOS, Writable: env.Writable}
	if p.Writable == nil {
		p.Writable = writable
	}
	tools, err := activeTools(env)
	if err != nil {
		return Plan{}, err
	}
	if len(tools) == 0 {
		return p, nil
	}
	dirs := dirsOf(env.Path)
	scan := append(slices.Clone(dirs), env.Bin) // leftovers in the bin dir count too
	seen := map[string]bool{}
	for _, dir := range uniqueDirs(scan) {
		ents, err := os.ReadDir(dir)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
				continue // a PATH entry that does not exist holds no files
			}
			return Plan{}, err
		}
		for _, e := range ents {
			for _, t := range tools {
				if !matches(t, e.Name()) {
					continue
				}
				path := filepath.Join(dir, e.Name())
				if seen[path] || !isExecutable(path) || env.Store.Managed(path) {
					continue
				}
				seen[path] = true
				p.Copies = append(p.Copies, Copy{Path: path, Tool: t.Name})
			}
		}
	}
	sort.Slice(p.Copies, func(i, j int) bool { return p.Copies[i].Path < p.Copies[j].Path })
	removed := map[string]bool{}
	for _, c := range p.Copies {
		removed[c.Path] = true
	}
	p.PathStep = pathStep(env, dirs, removed)
	return p, nil
}

// Build is Find plus an owner probe of every copy.
func Build(ctx context.Context, env Env) (Plan, error) {
	p, err := Find(env)
	if err != nil || env.Owner == nil {
		return p, err
	}
	for i := range p.Copies {
		o, err := env.Owner(ctx, p.Copies[i].Path)
		if err != nil {
			p.Copies[i].Unknown = true
			continue
		}
		p.Copies[i].Owner = o
	}
	return p, nil
}

// activeTools are the configured catalog tools with an active managed
// version: a system copy is never offered for removal before its
// replacement exists.
func activeTools(env Env) ([]catalog.Tool, error) {
	if env.Config == nil || env.Catalog == nil {
		return nil, nil
	}
	names := make([]string, 0, len(env.Config.CLIs))
	for n := range env.Config.CLIs {
		names = append(names, n)
	}
	sort.Strings(names)
	var out []catalog.Tool
	for _, n := range names {
		t, ok := env.Catalog.Get(n)
		if !ok {
			continue
		}
		act, err := env.Store.Active(t)
		if err != nil {
			return nil, err
		}
		if act != nil {
			out = append(out, t)
		}
	}
	return out, nil
}

var versionedRest = regexp.MustCompile(`^\d+-\d+-\d+`)

// matches reports whether name is one of t's binaries or a versioned
// leftover of one (talosctl-1-12-1).
func matches(t catalog.Tool, name string) bool {
	for _, b := range t.Binaries {
		if name == b {
			return true
		}
		if rest, ok := strings.CutPrefix(name, b+"-"); ok && versionedRest.MatchString(rest) {
			return true
		}
	}
	return false
}

// dirsOf splits a PATH value, keeping absolute entries only (a relative
// entry depends on the shell's working directory).
func dirsOf(pathEnv string) []string {
	var out []string
	for _, d := range filepath.SplitList(pathEnv) {
		if filepath.IsAbs(d) {
			out = append(out, filepath.Clean(d))
		}
	}
	return out
}

// uniqueDirs drops repeats, including a dir reached through a symlink to
// another entry (/bin -> /usr/bin), so a file is listed once.
func uniqueDirs(dirs []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, d := range dirs {
		key := d
		if r, err := filepath.EvalSymlinks(d); err == nil {
			key = r
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, d)
	}
	return out
}

func isExecutable(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.Mode().IsRegular() && fi.Mode().Perm()&0o111 != 0
}

// pathStep simulates PATH lookup for every managed binary with removed gone
// and returns the step needed when one would not reach the bin dir.
func pathStep(env Env, dirs []string, removed map[string]bool) *PathStep {
	tools, err := activeTools(env)
	if err != nil || len(tools) == 0 {
		return nil
	}
	bin := filepath.Clean(env.Bin)
	st := &PathStep{NotOnPath: !slices.Contains(dirs, bin)}
	var bins []string
	for _, t := range tools {
		bins = append(bins, t.Binaries...)
	}
	sort.Strings(bins)
	for _, b := range bins {
		found := ""
		for _, d := range dirs {
			p := filepath.Join(d, b)
			if removed[p] || !isExecutable(p) {
				continue
			}
			found = p
			break
		}
		switch {
		case found == "":
			st.Missing = append(st.Missing, b)
		case found == filepath.Join(bin, b) || env.Store.Managed(found):
		default:
			st.Elsewhere = append(st.Elsewhere, b+" would still resolve to "+found)
		}
	}
	if !st.NotOnPath && len(st.Elsewhere) == 0 && len(st.Missing) == 0 {
		return nil
	}
	return st
}

// writable reports whether the user may create and delete files in dir.
func writable(dir string) bool { return syscall.Access(dir, 0o2) == nil }
