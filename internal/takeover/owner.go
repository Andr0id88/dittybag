package takeover

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Andr0id88/dittybag/internal/runner"
)

// ProbeTimeout bounds each package manager query.
var ProbeTimeout = 5 * time.Second

// SystemOwner probes the package managers present on the machine, in this
// order: Homebrew (only for paths under its prefix), rpm, dpkg. Only tools
// look finds are run, always through r. A file none of them owns is
// unowned (the zero Owner); a probe that fails is an error.
func SystemOwner(r runner.Runner, look func(string) (string, error)) OwnerFunc {
	has := func(name string) bool { _, err := look(name); return err == nil }
	var brewOnce sync.Once
	var brewPrefix string
	var brewErr error
	return func(ctx context.Context, path string) (Owner, error) {
		if has("brew") {
			brewOnce.Do(func() { brewPrefix, brewErr = queryBrewPrefix(ctx, r) })
			if brewErr != nil {
				return Owner{}, brewErr
			}
			if o, ok, err := brewOwner(brewPrefix, path); ok || err != nil {
				return o, err
			}
		}
		if has("rpm") {
			out, err := query(ctx, r, "rpm", "-qf", "--qf", `%{NAME}\n`, path)
			if err != nil {
				return Owner{}, err
			}
			if pkg := firstLine(out); pkg != "" {
				remove := "sudo yum remove"
				if has("dnf") {
					remove = "sudo dnf remove"
				}
				return Owner{Remove: remove, Package: pkg}, nil
			}
		}
		if has("dpkg") {
			out, err := query(ctx, r, "dpkg", "-S", path)
			if err != nil {
				return Owner{}, err
			}
			if pkg := dpkgPackage(out); pkg != "" {
				return Owner{Remove: "sudo apt remove", Package: pkg}, nil
			}
		}
		return Owner{}, nil
	}
}

// query runs a package manager query. A non-zero exit means "not owned"
// and returns ""; anything else that goes wrong (a timeout, a missing
// binary) is an error.
func query(ctx context.Context, r runner.Runner, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, ProbeTimeout)
	defer cancel()
	stdout, _, err := r.Run(ctx, nil, name, args...)
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && ctx.Err() == nil {
			return "", nil
		}
		return "", err
	}
	return strings.TrimSpace(string(stdout)), nil
}

// firstLine is the first line of s: several rpm packages may own a file.
func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return strings.TrimSpace(line)
}

// dpkgPackage reads `dpkg -S` output ("pkg:arch, other: /path"), skipping
// diversion lines, and returns the first package.
func dpkgPackage(out string) string {
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "diversion by ") || !strings.Contains(line, ": ") {
			continue
		}
		pkgs, _, _ := strings.Cut(line, ": ")
		first, _, _ := strings.Cut(pkgs, ", ")
		name, _, _ := strings.Cut(first, ":") // drop the architecture
		return strings.TrimSpace(name)
	}
	return ""
}

func queryBrewPrefix(ctx context.Context, r runner.Runner) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, ProbeTimeout)
	defer cancel()
	stdout, _, err := r.Run(ctx, nil, "brew", "--prefix")
	if err != nil {
		return "", err
	}
	prefix := firstLine(string(stdout))
	if !filepath.IsAbs(prefix) {
		return "", fmt.Errorf("brew --prefix: unexpected output %q", prefix)
	}
	return filepath.Clean(prefix), nil
}

// brewOwner names the formula or cask path belongs to when it lies under
// prefix or resolves into a Cellar or Caskroom. ok is false for a path
// brew has nothing to do with; a path under the prefix that is neither is
// an error, never a guess.
func brewOwner(prefix, path string) (Owner, bool, error) {
	under := func(p string) bool { return strings.HasPrefix(p, prefix+string(filepath.Separator)) }
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		resolved = path
	}
	for _, p := range []string{resolved, path} {
		parts := strings.Split(filepath.ToSlash(p), "/")
		for i := 0; i+1 < len(parts); i++ {
			switch parts[i] {
			case "Cellar":
				return Owner{Remove: "brew uninstall", Package: parts[i+1]}, true, nil
			case "Caskroom":
				return Owner{Remove: "brew uninstall --cask", Package: parts[i+1]}, true, nil
			}
		}
	}
	if under(path) || under(resolved) {
		return Owner{}, true, fmt.Errorf("%s is under %s but not part of a formula", path, prefix)
	}
	return Owner{}, false, nil
}
