package takeover

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Andr0id88/dittybag/internal/runner"
)

// ProbeTimeout bounds each package manager query.
var ProbeTimeout = 5 * time.Second

// RpmOstreeRemove removes a layered package on an rpm-ostree system
// (Fedora Atomic, CoreOS), where dnf cannot. A package from the base image
// needs `rpm-ostree override remove` instead; the output says so.
const RpmOstreeRemove = "rpm-ostree uninstall"

// System describes the machine the owner probe runs on.
type System struct {
	GOOS string
	Home string
	// Ostree is set on rpm-ostree systems (/run/ostree-booted exists).
	Ostree bool
}

// errNoManager is the owner check's answer on Linux when no supported
// package manager could be asked about a system path.
var errNoManager = errors.New("no rpm or dpkg to ask")

// managedElsewhere names paths no supported package manager can answer
// for: snap aliases and the Nix store.
func managedElsewhere(path string) error {
	paths := []string{filepath.Clean(path)}
	if r, err := filepath.EvalSymlinks(path); err == nil {
		paths = append(paths, r)
	}
	for _, p := range paths {
		switch {
		case strings.HasPrefix(p, "/snap/"):
			return errors.New("installed by snap")
		case strings.HasPrefix(p, "/nix/store/"):
			return errors.New("in the Nix store")
		}
	}
	return nil
}

// usersOwn reports whether path is where a user installs by hand: $HOME
// or /usr/local.
func (s System) usersOwn(path string) bool {
	path = filepath.Clean(path)
	if s.Home != "" && strings.HasPrefix(path, filepath.Clean(s.Home)+string(filepath.Separator)) {
		return true
	}
	return strings.HasPrefix(path, "/usr/local/")
}

// Markers of a definite "no package owns this file".
const (
	rpmNotOwned  = "is not owned by any package"
	dpkgNotFound = "no path found matching pattern"
)

// packageName is what a package name may look like; anything else in a
// query's answer is unexpected output and leaves the owner unknown.
var packageName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+@-]*$`)

// SystemOwner probes the package managers present on the machine: Homebrew
// (for paths under its prefix), rpm, dpkg. Only tools look finds are run,
// always through r, each bounded by ProbeTimeout. A file is unowned only
// when every present manager says so explicitly; a failed query, several
// owners or unexpected output is an error (unknown owner). Snap and Nix
// paths are always unknown. On Linux without rpm or dpkg, only files under
// $HOME or /usr/local count as unowned.
func SystemOwner(r runner.Runner, sys System, look func(string) (string, error)) OwnerFunc {
	has := func(name string) bool { _, err := look(name); return err == nil }
	var brewOnce sync.Once
	var brewPrefix string
	var brewErr error
	return func(ctx context.Context, path string) (Owner, error) {
		if err := managedElsewhere(path); err != nil {
			return Owner{}, err
		}
		var brewUnknown error
		if has("brew") {
			brewOnce.Do(func() { brewPrefix, brewErr = queryBrewPrefix(ctx, r) })
			if brewErr != nil {
				brewUnknown = brewErr // other managers may still know
			} else if o, ok, err := brewOwner(brewPrefix, path); ok || err != nil {
				return o, err
			}
		}
		asked := false
		if has("rpm") {
			asked = true
			o, ok, err := rpmOwner(ctx, r, path, sys.Ostree, has("dnf"))
			if ok || err != nil {
				return o, err
			}
		}
		if has("dpkg") {
			asked = true
			o, ok, err := dpkgOwner(ctx, r, path)
			if ok || err != nil {
				return o, err
			}
		}
		if brewUnknown != nil {
			return Owner{}, fmt.Errorf("brew --prefix: %w", brewUnknown)
		}
		if sys.GOOS == "linux" && !asked && !sys.usersOwn(path) {
			return Owner{}, errNoManager
		}
		return Owner{}, nil
	}
}

// run runs one query with the probe timeout and returns stdout, and stdout
// and stderr together for matching the "not owned" markers.
func run(ctx context.Context, r runner.Runner, name string, args ...string) (stdout, all string, err error) {
	ctx, cancel := context.WithTimeout(ctx, ProbeTimeout)
	defer cancel()
	so, se, err := r.Run(ctx, nil, name, args...)
	if err == nil && ctx.Err() != nil {
		err = ctx.Err()
	}
	return string(so), string(so) + "\n" + string(se), err
}

// exitedNonZero reports whether err is a plain non-zero exit (not a
// timeout or a missing binary).
func exitedNonZero(ctx context.Context, err error) bool {
	var exit *exec.ExitError
	return errors.As(err, &exit) && ctx.Err() == nil
}

func rpmOwner(ctx context.Context, r runner.Runner, path string, ostree, dnf bool) (Owner, bool, error) {
	out, all, err := run(ctx, r, "rpm", "-qf", "--qf", `%{NAME}\n`, path)
	if err != nil {
		if exitedNonZero(ctx, err) && strings.Contains(all, rpmNotOwned) {
			return Owner{}, false, nil
		}
		return Owner{}, false, fmt.Errorf("rpm -qf %s: %w", path, err)
	}
	var names []string
	for _, l := range strings.Split(out, "\n") {
		if l = strings.TrimSpace(l); l != "" && !slices.Contains(names, l) {
			names = append(names, l)
		}
	}
	switch {
	case len(names) == 0:
		return Owner{}, false, fmt.Errorf("rpm -qf %s: no package in the answer", path)
	case len(names) > 1:
		return Owner{}, false, fmt.Errorf("rpm -qf %s: owned by several packages: %s", path, strings.Join(names, ", "))
	case !packageName.MatchString(names[0]):
		return Owner{}, false, fmt.Errorf("rpm -qf %s: unexpected answer %q", path, names[0])
	}
	remove := "sudo yum remove"
	switch {
	case ostree:
		remove = RpmOstreeRemove
	case dnf:
		remove = "sudo dnf remove"
	}
	return Owner{Remove: remove, Package: names[0]}, true, nil
}

func dpkgOwner(ctx context.Context, r runner.Runner, path string) (Owner, bool, error) {
	out, all, err := run(ctx, r, "dpkg", "-S", path)
	if err != nil {
		if exitedNonZero(ctx, err) && strings.Contains(all, dpkgNotFound) {
			return Owner{}, false, nil
		}
		return Owner{}, false, fmt.Errorf("dpkg -S %s: %w", path, err)
	}
	var names []string
	for _, line := range strings.Split(out, "\n") {
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "diversion by ") {
			continue
		}
		pkgs, _, ok := strings.Cut(line, ": ")
		if !ok {
			return Owner{}, false, fmt.Errorf("dpkg -S %s: unexpected answer %q", path, line)
		}
		for _, p := range strings.Split(pkgs, ", ") {
			name, _, _ := strings.Cut(strings.TrimSpace(p), ":") // drop the architecture
			if !packageName.MatchString(name) {
				return Owner{}, false, fmt.Errorf("dpkg -S %s: unexpected answer %q", path, line)
			}
			if !slices.Contains(names, name) {
				names = append(names, name)
			}
		}
	}
	switch len(names) {
	case 0:
		return Owner{}, false, fmt.Errorf("dpkg -S %s: no package in the answer", path)
	case 1:
		return Owner{Remove: "sudo apt remove", Package: names[0]}, true, nil
	}
	return Owner{}, false, fmt.Errorf("dpkg -S %s: owned by several packages: %s", path, strings.Join(names, ", "))
}

func queryBrewPrefix(ctx context.Context, r runner.Runner) (string, error) {
	out, _, err := run(ctx, r, "brew", "--prefix")
	if err != nil {
		return "", err
	}
	prefix := strings.TrimSpace(out)
	if !filepath.IsAbs(prefix) || strings.Contains(prefix, "\n") {
		return "", fmt.Errorf("unexpected output %q", prefix)
	}
	return filepath.Clean(prefix), nil
}

// brewOwner names the formula or cask path belongs to when path, or what
// it resolves to, lies under prefix: the first two parts below the prefix
// must be Cellar/<formula> or Caskroom/<cask>. ok is false for a path
// outside the prefix; a path under it that is neither is an error, never
// a guess.
func brewOwner(prefix, path string) (Owner, bool, error) {
	roots := []string{prefix}
	if r, err := filepath.EvalSymlinks(prefix); err == nil && r != prefix {
		roots = append(roots, r)
	}
	cands := []string{filepath.Clean(path)}
	if r, err := filepath.EvalSymlinks(path); err == nil {
		cands = append([]string{r}, cands...) // the resolved file names the formula
	}
	under := false
	for _, c := range cands {
		for _, root := range roots {
			rel, ok := strings.CutPrefix(c, root+string(filepath.Separator))
			if !ok {
				continue
			}
			under = true
			parts := strings.Split(filepath.ToSlash(rel), "/")
			if len(parts) < 3 || !packageName.MatchString(parts[1]) {
				continue
			}
			switch parts[0] {
			case "Cellar":
				return Owner{Remove: "brew uninstall", Package: parts[1]}, true, nil
			case "Caskroom":
				return Owner{Remove: "brew uninstall --cask", Package: parts[1]}, true, nil
			}
		}
	}
	if under {
		return Owner{}, true, fmt.Errorf("%s is under %s but not part of a formula or cask", path, prefix)
	}
	return Owner{}, false, nil
}
