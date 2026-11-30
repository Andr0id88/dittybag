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
	"sort"
	"strings"
	"syscall"
	"unicode"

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

// Copy is one file named like a managed binary that dittybag does not own.
type Copy struct {
	Path string
	Tool string
	// Bin is the managed binary the file is a copy of (kubectl for both
	// kubectl and kubectl-1-34-2).
	Bin string
	// Shadowing is set when PATH finds this file before dittybag's link of
	// the same name. Other copies only need removing if nothing uses them.
	Shadowing bool
	Owner     Owner
	// Unknown is set when the owner could not be determined; Reason says why.
	Unknown bool
	Reason  string
}

// ReadError is a PATH directory that could not be listed.
type ReadError struct {
	Dir string
	Err error
}

// PathStep is the PATH change still needed after the removals.
type PathStep struct {
	// NotOnPath is set when the bin dir is not on PATH at all.
	NotOnPath bool
	// Elsewhere names, per binary, the file PATH would still resolve.
	Elsewhere []Resolved
	// Missing lists binaries PATH would not find at all.
	Missing []string
}

// Resolved is a binary and the file PATH resolves it to. Unknown is set
// when that file is a copy whose owner could not be determined, which the
// plan does not remove.
type Resolved struct {
	Bin, Path string
	Unknown   bool
}

// Plan is what the user has to run.
type Plan struct {
	Bin      string
	Home     string
	Shell    string
	GOOS     string
	Copies   []Copy
	PathStep *PathStep
	// Unreadable lists PATH dirs that could not be read: copies there are
	// missing from the plan.
	Unreadable []ReadError
	Writable   func(dir string) bool
}

// Empty reports whether there is nothing to do or report.
func (p Plan) Empty() bool {
	return len(p.Copies) == 0 && p.PathStep == nil && len(p.Unreadable) == 0
}

// Removable counts the shadowing copies the plan prints a live command for.
func (p Plan) Removable() int {
	n := 0
	for _, c := range p.Copies {
		if c.Shadowing && !c.Unknown && !hasControl(c.Path) {
			n++
		}
	}
	return n
}

// shortReason is the first line of err, at most 60 characters.
func shortReason(err error) string {
	s, _, _ := strings.Cut(err.Error(), "\n")
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > 60 {
		s = string(r[:57]) + "..."
	}
	return s
}

// Shadowing counts the copies that win over dittybag's links today.
func (p Plan) Shadowing() int {
	n := 0
	for _, c := range p.Copies {
		if c.Shadowing {
			n++
		}
	}
	return n
}

// Find lists the copies and the PATH step without probing owners: it only
// reads directories, so it is cheap enough for the TUI. A PATH dir that
// cannot be read is recorded in Unreadable; err is for config or store
// reads.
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
	dirs := uniqueDirs(dirsOf(env.Path))
	binIdx := indexOf(dirs, env.Bin) // -1: the bin dir is not on PATH
	scan := dirs
	if binIdx < 0 {
		scan = append(scan, filepath.Clean(env.Bin)) // leftovers in the bin dir count too
	}
	for i, dir := range scan {
		ents, err := os.ReadDir(dir)
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR) {
				p.Unreadable = append(p.Unreadable, ReadError{Dir: dir, Err: err})
			}
			continue // a PATH entry that does not exist holds no files
		}
		for _, e := range ents {
			t, bin, ok := match(tools, e.Name())
			if !ok {
				continue
			}
			path := filepath.Join(dir, e.Name())
			if !isExecutable(path) || env.Store.Managed(path) {
				continue
			}
			link := filepath.Join(env.Bin, e.Name())
			shadows := env.Store.Owned(link) && i < len(dirs) && (binIdx < 0 || i < binIdx)
			p.Copies = append(p.Copies, Copy{Path: path, Tool: t.Name, Bin: bin, Shadowing: shadows})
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

// Build is Find plus an owner probe of every copy. A path with control
// characters is never probed: it can only be shown escaped, never in a
// command.
func Build(ctx context.Context, env Env) (Plan, error) {
	p, err := Find(env)
	if err != nil {
		return p, err
	}
	for i := range p.Copies {
		c := &p.Copies[i]
		if hasControl(c.Path) {
			c.Unknown, c.Reason = true, "path has control characters"
			continue
		}
		if env.Owner == nil {
			continue
		}
		o, err := env.Owner(ctx, c.Path)
		if err != nil {
			c.Unknown, c.Reason = true, shortReason(err)
			continue
		}
		c.Owner = o
	}
	// Unknown-owner copies only get commented commands, so they may stay.
	removed, unknown := map[string]bool{}, map[string]bool{}
	for _, c := range p.Copies {
		if c.Unknown {
			unknown[c.Path] = true
		} else {
			removed[c.Path] = true
		}
	}
	p.PathStep = pathStep(env, uniqueDirs(dirsOf(env.Path)), removed)
	if p.PathStep != nil {
		for i := range p.PathStep.Elsewhere {
			p.PathStep.Elsewhere[i].Unknown = unknown[p.PathStep.Elsewhere[i].Path]
		}
	}
	return p, nil
}

// activeTools are the configured catalog tools whose every binary has a
// working managed link: a system copy is never offered for removal before
// its replacement runs.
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
		if act != nil && replaced(env, t) {
			out = append(out, t)
		}
	}
	return out, nil
}

// replaced reports whether every binary of t is an owned link in the bin
// dir whose target exists and is executable.
func replaced(env Env, t catalog.Tool) bool {
	for _, b := range t.Binaries {
		link := filepath.Join(env.Bin, b)
		if !env.Store.Owned(link) || !isExecutable(link) {
			return false
		}
	}
	return len(t.Binaries) > 0
}

// match finds the tool name is a copy of: one of its binaries, or a
// versioned name of one (talosctl-1-12-1), anchored like the store's.
func match(tools []catalog.Tool, name string) (catalog.Tool, string, bool) {
	for _, t := range tools {
		for _, b := range t.Binaries {
			if name == b || store.IsVersioned(b, name) {
				return t, b, true
			}
		}
	}
	return catalog.Tool{}, "", false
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

// resolveDir is dir with symlinks resolved, or dir when that fails.
func resolveDir(dir string) string {
	if r, err := filepath.EvalSymlinks(dir); err == nil {
		return r
	}
	return filepath.Clean(dir)
}

// uniqueDirs drops repeats, including a dir reached through a symlink to
// another entry (/bin -> /usr/bin), so a file is listed once.
func uniqueDirs(dirs []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, d := range dirs {
		key := resolveDir(d)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, d)
	}
	return out
}

// indexOf is the position of the dir that resolves to the same place as
// dir, or -1.
func indexOf(dirs []string, dir string) int {
	want := resolveDir(dir)
	for i, d := range dirs {
		if resolveDir(d) == want {
			return i
		}
	}
	return -1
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
	dirs = uniqueDirs(dirs)
	binIdx := indexOf(dirs, env.Bin)
	st := &PathStep{NotOnPath: binIdx < 0}
	var bins []string
	for _, t := range tools {
		bins = append(bins, t.Binaries...)
	}
	sort.Strings(bins)
	for _, b := range bins {
		found, at := "", -1
		for i, d := range dirs {
			p := filepath.Join(d, b)
			if removed[p] || !isExecutable(p) {
				continue
			}
			found, at = p, i
			break
		}
		switch {
		case found == "":
			st.Missing = append(st.Missing, b)
		case at == binIdx || env.Store.Managed(found):
		default:
			st.Elsewhere = append(st.Elsewhere, Resolved{Bin: b, Path: found})
		}
	}
	if !st.NotOnPath && len(st.Elsewhere) == 0 && len(st.Missing) == 0 {
		return nil
	}
	return st
}

// writable reports whether the user may create and delete files in dir.
func writable(dir string) bool { return syscall.Access(dir, 0o2) == nil }

// hasControl reports whether s holds a character a terminal or shell
// could treat as a line break or escape.
func hasControl(s string) bool { return strings.IndexFunc(s, unicode.IsControl) >= 0 }
