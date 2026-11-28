// Package probe finds tools installed outside dittybag and reads their
// versions. First-run adoption and Observe share it.
package probe

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"time"

	"github.com/Andr0id88/dittybag/internal/runner"
	"github.com/Andr0id88/dittybag/internal/version"
)

// Timeout bounds each version command so a hung tool cannot hang startup.
var Timeout = 5 * time.Second

var versionRe = regexp.MustCompile(`v?(\d+)\.(\d+)\.(\d+)`)

// Version runs path with args and returns the first version found in
// stdout, then stderr. A failed command, no version or a 0.0.x version
// (source builds print v0.0.0+unknown; no such release exists) is not ok.
func Version(ctx context.Context, r runner.Runner, path string, args []string) (version.V, bool) {
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	stdout, stderr, err := r.Run(ctx, nil, path, args...)
	if err != nil {
		return version.V{}, false
	}
	for _, out := range [][]byte{stdout, stderr} {
		m := versionRe.FindSubmatch(out)
		if m == nil {
			continue
		}
		var n [3]int
		for i := range n {
			n[i], _ = strconv.Atoi(string(m[i+1]))
		}
		if n[0] == 0 && n[1] == 0 {
			return version.V{}, false
		}
		return version.V{Major: n[0], Minor: n[1], Patch: n[2]}, true
	}
	return version.V{}, false
}

// errNotFound is returned by LookPath's func when no candidate qualifies.
var errNotFound = errors.New("executable file not found in PATH")

// LookPath returns a lookup that walks the directories of pathEnv in order
// and returns the first executable named name for which skip (if set) is
// false. Empty and relative entries (the current directory) are ignored.
func LookPath(pathEnv string, skip func(string) bool) func(string) (string, error) {
	return func(name string) (string, error) {
		for _, dir := range filepath.SplitList(pathEnv) {
			if !filepath.IsAbs(dir) {
				continue
			}
			p, err := exec.LookPath(filepath.Join(dir, name))
			if err != nil {
				continue
			}
			if skip != nil && skip(p) {
				continue
			}
			return p, nil
		}
		return "", &exec.Error{Name: name, Err: errNotFound}
	}
}
