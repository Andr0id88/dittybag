// Package runner runs external commands. Everything dittybag executes goes
// through a Runner; Guarded makes cluster writes impossible by construction.
package runner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Runner runs one command. env entries are appended to os.Environ(); name
// may be an absolute path.
type Runner interface {
	Run(ctx context.Context, env []string, name string, args ...string) (stdout, stderr []byte, err error)
}

// StdinRunner is a Runner that can also feed a command's standard input.
type StdinRunner interface {
	Runner
	RunStdin(ctx context.Context, stdin []byte, name string, args ...string) (stdout, stderr []byte, err error)
}

// Starter starts a command without waiting for it: for programs that
// outlive the call, like a browser opener.
type Starter interface {
	Start(ctx context.Context, name string, args ...string) error
}

// Exec runs real processes.
type Exec struct{}

// startGrace is how long Start watches a started process for an early
// exit.
const startGrace = 500 * time.Millisecond

// Start implements Starter. The process gets the null device for stdin,
// stdout and stderr and its own session where the OS has one, so neither
// a terminal signal nor dittybag exiting reaches it. Start waits up to
// startGrace for an early exit: a non-zero one (an opener with no browser
// to start) is an error, a clean one is success. A process still running
// then is left to run and reaped in the background. ctx only stops a start
// that has not happened yet.
func (Exec) Start(ctx context.Context, name string, args ...string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	cmd := exec.Command(name, args...) // not CommandContext: never killed
	detach(cmd)
	if err := cmd.Start(); err != nil {
		return &cmdError{msg: fmt.Sprintf("%s: %v", filepath.Base(name), err), err: err}
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }() // reap it, so no zombie remains
	t := time.NewTimer(startGrace)
	defer t.Stop()
	select {
	case err := <-exited:
		if err != nil {
			return &cmdError{msg: fmt.Sprintf("%s: %v", filepath.Base(name), err), err: err}
		}
	case <-t.C:
	}
	return nil
}

const stderrTail = 500

// Run implements Runner. A non-zero exit returns an error naming the command
// and the last 500 bytes of stderr; stdout and stderr are still returned.
func (Exec) Run(ctx context.Context, env []string, name string, args ...string) ([]byte, []byte, error) {
	return run(ctx, env, nil, name, args)
}

// RunStdin is Run with stdin connected to the given bytes.
func (Exec) RunStdin(ctx context.Context, stdin []byte, name string, args ...string) ([]byte, []byte, error) {
	return run(ctx, nil, bytes.NewReader(stdin), name, args)
}

func run(ctx context.Context, env []string, stdin io.Reader, name string, args []string) ([]byte, []byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), env...)
	cmd.Stdin = stdin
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
		return so.Bytes(), se.Bytes(), &cmdError{msg: msg, err: err}
	}
	return so.Bytes(), se.Bytes(), nil
}

// cmdError keeps the message format of a failed command while exposing the
// underlying error (exec.ErrNotFound, *exec.ExitError) to errors.Is/As.
type cmdError struct {
	msg string
	err error
}

func (e *cmdError) Error() string { return e.msg }
func (e *cmdError) Unwrap() error { return e.err }

// ErrForbidden is returned by Guarded for any command that could write to a cluster.
var ErrForbidden = errors.New("forbidden: dittybag never runs this against a cluster")

// krewAllowed are the only `kubectl krew` subcommands dittybag may run.
// Krew never touches clusters; the list just keeps the surface explicit.
var krewAllowed = map[string]bool{
	"list": true, "search": true, "install": true, "upgrade": true,
	"uninstall": true, "update": true, "version": true, "info": true,
}

// clusterBin matches kubectl and talosctl, including the versioned names the
// store creates (kubectl-1-34-2, talosctl-1-12-0-beta-1) and any case.
// A bare "kubectl-" prefix is not matched: kubectl-krew and other plugins
// legitimately start with it.
var clusterBin = regexp.MustCompile(`^(kubectl|talosctl)(-[0-9].*)?(\.exe)?$`)

// kindOf returns "kubectl", "talosctl" or "" for a file name.
func kindOf(base string) string {
	m := clusterBin.FindStringSubmatch(strings.ToLower(base))
	if m == nil {
		return ""
	}
	return m[1]
}

// kinds returns the cluster tool kinds name could be: by its own base name
// and by the base name of whatever it resolves to (bare names via PATH, then
// symlinks). If a path exists but cannot be resolved the call fails closed.
func kinds(name string) (map[string]bool, error) {
	res := map[string]bool{}
	if k := kindOf(filepath.Base(name)); k != "" {
		res[k] = true
	}
	p := name
	if !strings.ContainsRune(name, filepath.Separator) {
		lp, err := exec.LookPath(name)
		if err != nil {
			return res, nil // not found: exec will fail on its own
		}
		p = lp
	}
	rp, err := filepath.EvalSymlinks(p)
	if err != nil {
		if _, serr := os.Lstat(p); serr == nil {
			return nil, fmt.Errorf("%w: cannot resolve %s: %v", ErrForbidden, name, err)
		}
		return res, nil
	}
	if k := kindOf(filepath.Base(rp)); k != "" {
		res[k] = true
	}
	return res, nil
}

// New is the production runner: real processes behind the cluster guard.
func New() StdinRunner { return Guarded(Exec{}).(StdinRunner) }

// Guarded wraps r so that kubectl and talosctl can only run their local or
// read-only entry points. The check is strictly positional: a leading flag
// (`kubectl --context x apply`) is refused, since flags could hide the verb.
//   - kubectl: args[0] must be exactly "krew" (then args[1] must be one of
//     the allowed krew subcommands) or "version"
//   - talosctl: args[0] must be exactly "version"
//
// A command counts as kubectl/talosctl if its base name matches (any case,
// optional -<version> suffix, optional .exe) or if it resolves, via PATH and
// symlinks, to such a file. All other binaries pass through.
//
// kubectl and talosctl must never be routed through wrappers (sh -c, env,
// xargs, ...): the guard only sees the command it is given and cannot look
// inside a wrapper.
//
// The result also implements StdinRunner; its RunStdin applies the same
// checks and fails if r itself cannot take stdin.
func Guarded(r Runner) Runner { return guarded{r} }

type guarded struct{ inner Runner }

func (g guarded) Run(ctx context.Context, env []string, name string, args ...string) ([]byte, []byte, error) {
	if err := check(name, args); err != nil {
		return nil, nil, err
	}
	return g.inner.Run(ctx, env, name, args...)
}

// Start implements Starter with the same checks as Run; it fails if r
// itself cannot start detached commands.
func (g guarded) Start(ctx context.Context, name string, args ...string) error {
	if err := check(name, args); err != nil {
		return err
	}
	s, ok := g.inner.(Starter)
	if !ok {
		return fmt.Errorf("runner %T cannot start detached commands", g.inner)
	}
	return s.Start(ctx, name, args...)
}

// RunStdin implements StdinRunner.
func (g guarded) RunStdin(ctx context.Context, stdin []byte, name string, args ...string) ([]byte, []byte, error) {
	if err := check(name, args); err != nil {
		return nil, nil, err
	}
	sr, ok := g.inner.(StdinRunner)
	if !ok {
		return nil, nil, fmt.Errorf("runner %T cannot feed stdin", g.inner)
	}
	return sr.RunStdin(ctx, stdin, name, args...)
}

// check returns ErrForbidden when name args could write to a cluster.
func check(name string, args []string) error {
	ks, err := kinds(name)
	if err != nil {
		return err
	}
	ok := true
	if ks["kubectl"] {
		switch {
		case len(args) >= 1 && args[0] == "version":
		case len(args) >= 2 && args[0] == "krew" && krewAllowed[args[1]]:
		default:
			ok = false
		}
	}
	if ks["talosctl"] && (len(args) < 1 || args[0] != "version") {
		ok = false
	}
	if !ok {
		return fmt.Errorf("%w: %s %s", ErrForbidden, filepath.Base(name), strings.Join(args, " "))
	}
	return nil
}

// Result is a canned Fake response.
type Result struct {
	Stdout, Stderr string
	Err            error
}

// Fake is a test Runner. Results is keyed by filepath.Base(name) + " " +
// strings.Join(args, " "); Calls records every key. OnRun, if set, is
// called before the lookup so tests can inspect env and the real name.
// Run and RunStdin are safe for concurrent use; OnRun is called under the
// same lock.
type Fake struct {
	mu      sync.Mutex
	Results map[string]Result
	Calls   []string
	Stdin   map[string][]byte // what RunStdin was given, keyed like Results
	OnRun   func(env []string, name string, args []string)
}

func keyOf(name string, args []string) string {
	return filepath.Base(name) + " " + strings.Join(args, " ")
}

// Run implements Runner.
func (f *Fake) Run(ctx context.Context, env []string, name string, args ...string) ([]byte, []byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.run(env, name, args)
}

func (f *Fake) run(env []string, name string, args []string) ([]byte, []byte, error) {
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

// Start implements Starter: it records and answers like Run.
func (f *Fake) Start(_ context.Context, name string, args ...string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, _, err := f.run(nil, name, args)
	return err
}

// RunStdin implements StdinRunner and records stdin in Stdin.
func (f *Fake) RunStdin(ctx context.Context, stdin []byte, name string, args ...string) ([]byte, []byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := keyOf(name, args)
	if f.Stdin == nil {
		f.Stdin = map[string][]byte{}
	}
	f.Stdin[key] = append([]byte(nil), stdin...)
	return f.run(nil, name, args)
}
