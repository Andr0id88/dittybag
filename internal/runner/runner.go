// Package runner runs external commands. Everything dittybag executes goes
// through a Runner; Guarded makes cluster writes impossible by construction.
package runner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Runner runs one command. env entries are appended to os.Environ(); name
// may be an absolute path.
type Runner interface {
	Run(ctx context.Context, env []string, name string, args ...string) (stdout, stderr []byte, err error)
}

// Exec runs real processes.
type Exec struct{}

const stderrTail = 500

// Run implements Runner. A non-zero exit returns an error naming the command
// and the last 500 bytes of stderr; stdout and stderr are still returned.
func (Exec) Run(ctx context.Context, env []string, name string, args ...string) ([]byte, []byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), env...)
	var so, se bytes.Buffer
	cmd.Stdout, cmd.Stderr = &so, &se
	if err := cmd.Run(); err != nil {
		tail := bytes.TrimSpace(se.Bytes())
		if len(tail) > stderrTail {
			tail = bytes.TrimSpace(tail[len(tail)-stderrTail:])
		}
		msg := fmt.Sprintf("%s: %v", filepath.Base(name), err)
		if len(tail) > 0 {
			msg += ": " + string(tail)
		}
		return so.Bytes(), se.Bytes(), errors.New(msg)
	}
	return so.Bytes(), se.Bytes(), nil
}

// ErrForbidden is returned by Guarded for any command that could write to a cluster.
var ErrForbidden = errors.New("forbidden: dittybag never runs this against a cluster")

// krewAllowed are the only `kubectl krew` subcommands dittybag may run.
// Krew never touches clusters; the list just keeps the surface explicit.
var krewAllowed = map[string]bool{
	"list": true, "search": true, "install": true, "upgrade": true,
	"uninstall": true, "update": true, "version": true, "info": true,
}

func baseName(name string) string {
	return strings.TrimSuffix(filepath.Base(name), ".exe")
}

// Guarded wraps r so that kubectl and talosctl can only run their local or
// read-only entry points. The check is strictly positional: a leading flag
// (`kubectl --context x apply`) is refused, since flags could hide the verb.
//   - kubectl: args[0] must be exactly "krew" (then args[1] must be one of
//     the allowed krew subcommands) or "version"
//   - talosctl: args[0] must be exactly "version"
//
// All other binaries pass through.
func Guarded(r Runner) Runner { return guarded{r} }

type guarded struct{ inner Runner }

func (g guarded) Run(ctx context.Context, env []string, name string, args ...string) ([]byte, []byte, error) {
	ok := true
	switch baseName(name) {
	case "kubectl":
		switch {
		case len(args) >= 1 && args[0] == "version":
		case len(args) >= 2 && args[0] == "krew" && krewAllowed[args[1]]:
		default:
			ok = false
		}
	case "talosctl":
		ok = len(args) >= 1 && args[0] == "version"
	}
	if !ok {
		return nil, nil, fmt.Errorf("%w: %s %s", ErrForbidden, filepath.Base(name), strings.Join(args, " "))
	}
	return g.inner.Run(ctx, env, name, args...)
}

// Result is a canned Fake response.
type Result struct {
	Stdout, Stderr string
	Err            error
}

// Fake is a test Runner. Results is keyed by filepath.Base(name) + " " +
// strings.Join(args, " "); Calls records every key. OnRun, if set, is
// called before the lookup so tests can inspect env and the real name.
type Fake struct {
	Results map[string]Result
	Calls   []string
	OnRun   func(env []string, name string, args []string)
}

func keyOf(name string, args []string) string {
	return filepath.Base(name) + " " + strings.Join(args, " ")
}

// Run implements Runner.
func (f *Fake) Run(ctx context.Context, env []string, name string, args ...string) ([]byte, []byte, error) {
	key := keyOf(name, args)
	f.Calls = append(f.Calls, key)
	if f.OnRun != nil {
		f.OnRun(env, name, args)
	}
	res, ok := f.Results[key]
	if !ok {
		return nil, nil, fmt.Errorf("fake: unexpected call: %s", key)
	}
	return []byte(res.Stdout), []byte(res.Stderr), res.Err
}
