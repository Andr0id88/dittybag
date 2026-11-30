package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/spf13/cobra"

	"github.com/Andr0id88/dittybag/internal/adopt"
	"github.com/Andr0id88/dittybag/internal/apply"
	"github.com/Andr0id88/dittybag/internal/config"
	"github.com/Andr0id88/dittybag/internal/cron"
	"github.com/Andr0id88/dittybag/internal/doctor"
	"github.com/Andr0id88/dittybag/internal/helm"
	"github.com/Andr0id88/dittybag/internal/krew"
	"github.com/Andr0id88/dittybag/internal/plan"
	"github.com/Andr0id88/dittybag/internal/probe"
	"github.com/Andr0id88/dittybag/internal/runner"
	"github.com/Andr0id88/dittybag/internal/takeover"
	"github.com/Andr0id88/dittybag/internal/tui"
	"github.com/Andr0id88/dittybag/internal/version"
)

// isTerminal reports whether stdout is a terminal; tests replace it.
var isTerminal = stdoutIsTTY

// runTUI is `dittybag` without a subcommand.
func runTUI(cmd *cobra.Command, v BuildInfo) error {
	stderr := cmd.ErrOrStderr()
	if !isTerminal() {
		fmt.Fprintln(stderr, "dittybag: the interactive screen needs a terminal.")
		fmt.Fprintln(stderr, "Run `dittybag sync` to update the configured tools without one, or `dittybag --help` for all commands.")
		return exitError{exitConfig}
	}
	ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	d, err := loadDeps(ctx, os.Getenv)
	if err != nil {
		fmt.Fprintln(stderr, "dittybag:", err)
		return exitError{exitFailed}
	}
	var adopted []string
	firstRun := false
	if d.CfgErr != nil {
		if !errors.Is(d.CfgErr, fs.ErrNotExist) {
			fmt.Fprintln(stderr, "dittybag:", d.CfgErr)
			return exitError{exitConfig}
		}
		fmt.Fprintln(stderr, "First run: looking for tools already on this machine...")
		var cfg *config.Config
		cfg, adopted, err = adoptMachine(ctx, d)
		if err == nil {
			d, err = deps(ctx, d.Paths, cfg, os.Getenv)
		}
		if err != nil {
			fmt.Fprintln(stderr, "dittybag:", err)
			return exitError{exitFailed}
		}
		firstRun = true
	}
	td := tuiDeps(ctx, d, firstRun, adopted)
	td.Version = tuiVersion(v)
	noMouse, _ := cmd.Flags().GetBool("no-mouse")
	td.Mouse = mouseOn(noMouse, os.Getenv)
	td.Open = browserOpener(d.runner(), runtime.GOOS, os.Getenv, d.lookPath())
	final, err := tea.NewProgram(tui.New(td), tea.WithContext(ctx)).Run()
	if err != nil && !errors.Is(err, tea.ErrProgramKilled) {
		fmt.Fprintln(stderr, "dittybag:", err)
		return exitError{exitFailed}
	}
	// The alt screen is closed now: a line printed here stays visible.
	if fm, ok := final.(tui.Model); ok && err == nil {
		printExitHint(cmd.OutOrStdout(), d, fm.Saved(), os.Getenv)
	}
	return nil
}

// printExitHint tells the user, after the TUI exits, that old copies still
// shadow managed tools. It only lists directories (takeover.Find): no
// owner is probed. A read error prints nothing; takeover reports it.
func printExitHint(w io.Writer, d *Deps, cfg *config.Config, getenv func(string) string) {
	if n, _ := takeoverHint(d.withConfig(cfg), getenv); n > 0 {
		fmt.Fprintln(w, "Old copies still shadow managed tools: run dittybag takeover")
	}
}

// mouseOn reports whether the TUI reports the mouse: on unless --no-mouse
// or DITTYBAG_NO_MOUSE (any value but 0) turns it off for terminals whose
// text selection it would take over.
func mouseOn(noMouse bool, getenv func(string) string) bool {
	if noMouse {
		return false
	}
	v := getenv("DITTYBAG_NO_MOUSE")
	return v == "" || v == "0"
}

// browserOpener opens a web URL with xdg-open (Linux and the BSDs, only with
// a display) or open (macOS), started detached through the guarded runner:
// it returns once the opener runs, so a browser it keeps in the foreground
// holds nothing up. Any other case is an error, and the TUI shows and
// copies the URL instead.
func browserOpener(r runner.Runner, goos string, getenv func(string) string, look func(string) (string, error)) func(context.Context, string) error {
	return func(ctx context.Context, u string) error {
		if !strings.HasPrefix(u, "https://") && !strings.HasPrefix(u, "http://") {
			return fmt.Errorf("not a web address: %s", u)
		}
		name := "xdg-open"
		switch goos {
		case "darwin":
			name = "open"
		case "linux", "freebsd", "openbsd", "netbsd", "dragonfly":
			if getenv("DISPLAY") == "" && getenv("WAYLAND_DISPLAY") == "" {
				return errors.New("no display to open a browser on")
			}
		default:
			return fmt.Errorf("opening a browser is not supported on %s", goos)
		}
		s, ok := r.(runner.Starter)
		if !ok {
			return fmt.Errorf("runner %T cannot start an opener", r)
		}
		bin, err := look(name)
		if err != nil {
			return fmt.Errorf("%s not found: %w", name, err)
		}
		return s.Start(ctx, bin, u)
	}
}

// tuiVersion is the version the TUI header shows, from the same build info
// as `dittybag version`.
func tuiVersion(v BuildInfo) string {
	if v = withBuildInfo(v); v.Version != "" {
		return v.Version
	}
	return "(devel)"
}

// adoptMachine builds the first-run config from what is installed. d holds
// only paths: there is no config yet.
func adoptMachine(ctx context.Context, d *Deps) (*config.Config, []string, error) {
	base, err := deps(ctx, d.Paths, &config.Config{Version: 1}, os.Getenv)
	if err != nil {
		return nil, nil, err
	}
	var k *krew.Krew
	if ok := observableKrew(base); ok != nil && ok.Present() {
		k = ok
	}
	return adopt.Adopt(ctx, base.Catalog, base.runner(), base.lookPath(), k, observableHelm(base))
}

// lookPath returns the configured LookPath or exec.LookPath.
func (d *Deps) lookPath() func(string) (string, error) {
	if d.LookPath != nil {
		return d.LookPath
	}
	return exec.LookPath
}

// sysLookPath returns the configured SysLookPath, or a walk of $PATH that
// skips paths resolving into dittybag's tools dir, so a system copy behind the bin dir is found.
func (d *Deps) sysLookPath() func(string) (string, error) {
	if d.SysLookPath != nil {
		return d.SysLookPath
	}
	return probe.LookPath(os.Getenv("PATH"), d.Store.Managed)
}

// tildePath shows p with a leading home dir as "~".
func tildePath(p, home string) string {
	if home == "" {
		return p
	}
	if p == home {
		return "~"
	}
	if rel, ok := strings.CutPrefix(p, strings.TrimSuffix(home, string(filepath.Separator))+string(filepath.Separator)); ok {
		return "~" + string(filepath.Separator) + rel
	}
	return p
}

// observableBin is bin when it exists, else name found on PATH, else "". A
// managed binary that a plan is about to install (adopted from elsewhere on
// the first run) does not exist yet; the one on PATH shares krew's root and
// helm's repository config, so it observes the same state.
func (d *Deps) observableBin(bin, name string) string {
	if _, err := os.Stat(bin); err == nil {
		return bin
	}
	found, err := d.lookPath()(name)
	if err != nil {
		return ""
	}
	abs, err := filepath.Abs(found)
	if err != nil {
		return ""
	}
	if _, err := os.Stat(abs); err != nil {
		return ""
	}
	return abs
}

// observableHelm is d.Helm with a binary that exists now, or nil.
func observableHelm(d *Deps) *helm.Helm {
	if d.Helm == nil {
		return nil
	}
	bin := d.observableBin(d.Helm.Bin, "helm")
	if bin == "" {
		return nil
	}
	h := *d.Helm
	h.Bin = bin
	return &h
}

// observableKrew is d.Krew with a kubectl that exists now, or nil.
func observableKrew(d *Deps) *krew.Krew {
	if d.Krew == nil {
		return nil
	}
	kubectl := d.observableBin(d.Krew.Kubectl, "kubectl")
	if kubectl == "" {
		return nil
	}
	k := *d.Krew
	k.Kubectl = kubectl
	return &k
}

// withConfig is d with krew and helm resolved for cfg (a newly ticked helm
// lives in the bin dir once applied).
func (d *Deps) withConfig(cfg *config.Config) *Deps {
	c := *d
	c.Cfg = cfg
	c.wireTools()
	return &c
}

// tuiDeps adapts the command's dependencies to the TUI. Apply takes the same
// lock as sync and resolves krew and helm from the last saved config.
func tuiDeps(ctx context.Context, d *Deps, firstRun bool, adopted []string) tui.Deps {
	return tuiDepsEnv(ctx, d, firstRun, adopted, os.Getenv)
}

// stdinRunner is d's runner, guarded, able to feed the crontab its input.
func (d *Deps) stdinRunner() (runner.StdinRunner, error) {
	r, ok := runner.Guarded(d.runner()).(runner.StdinRunner)
	if !ok {
		return nil, errors.New("runner cannot feed stdin")
	}
	return r, nil
}

// cronTimeout bounds one crontab change from the TUI.
const cronTimeout = 10 * time.Second

// tuiDepsEnv is tuiDeps with the environment PATH and SHELL come from.
func tuiDepsEnv(ctx context.Context, d *Deps, firstRun bool, adopted []string, getenv func(string) string) tui.Deps {
	var mu sync.Mutex
	current := d.Cfg
	cur := func() *Deps {
		mu.Lock()
		defer mu.Unlock()
		return d.withConfig(current)
	}
	return tui.Deps{
		Context: ctx,
		Config:  d.Cfg, FirstRun: firstRun, Adopted: adopted, Catalog: d.Catalog,
		BinDir:    tildePath(d.Paths.Bin, d.Paths.Home),
		BinDirAbs: d.Paths.Bin,
		Observe: func(ctx context.Context, cfg *config.Config) plan.State {
			dd := d.withConfig(cfg)
			sys := &plan.SystemProbe{R: dd.runner(), LookPath: dd.sysLookPath()}
			// Pinned tools' releases too, so the TUI can show what is newer
			// in their major and u can move the pin.
			return plan.ObserveWith(ctx, plan.ObserveOptions{IncludePinned: true}, cfg, dd.Catalog, dd.Store, dd.Source, observableKrew(dd), observableHelm(dd), dd.lookPath(), sys)
		},
		KrewIndex: func(ctx context.Context) ([]krew.IndexEntry, error) {
			k := observableKrew(cur())
			if k == nil || !k.Present() {
				return nil, errors.New("krew not installed")
			}
			return k.Index(ctx)
		},
		Apply: func(ctx context.Context, p plan.Plan, progress func(plan.Action, error)) (apply.Result, error) {
			unlock, err := apply.Lock(d.Paths)
			if err != nil {
				return apply.Result{}, err
			}
			defer unlock()
			dd := cur()
			// The TUI still prints finished actions only.
			return apply.Execute(ctx, dd.applyEnv(), p, func(e apply.Event) {
				if e.Kind == apply.Finished && progress != nil {
					progress(e.Action, e.Err)
				}
			}), nil
		},
		SaveConfig: func(cfg *config.Config) error {
			if err := config.Save(d.Paths.ConfigFile(), cfg); err != nil {
				return err
			}
			mu.Lock()
			current = cfg
			mu.Unlock()
			return nil
		},
		LastSync: func() (*apply.Summary, error) { return apply.ReadSummary(d.Paths) },
		Takeover: func(context.Context) (int, bool) { return takeoverHint(cur(), getenv) },
		// TakeoverPlan probes owners like `dittybag takeover`; the TUI only
		// shows and copies the block.
		TakeoverPlan: func(ctx context.Context) (string, error) {
			p, err := buildTakeover(ctx, cur(), getenv)
			if err != nil {
				return "", err
			}
			return takeover.Render(p), nil
		},
		// CronStatus reads the crontab through the guarded runner, as
		// doctor does; a missing crontab command surfaces as exec.ErrNotFound.
		CronStatus: func(ctx context.Context) ([]string, error) {
			ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
			defer cancel()
			tab, err := cron.Read(ctx, d.runner())
			if err != nil {
				return nil, err
			}
			return cron.Lines(tab), nil
		},
		CronBinary: func() (string, error) {
			bin, err := executable()
			if err != nil {
				return "", err
			}
			return bin, cronRefusal(bin)
		},
		// CronInstall and CronRemove are `dittybag cron install --yes` and
		// `cron remove`: only the dittybag line changes.
		CronInstall: func(ctx context.Context, bin string) error {
			if err := cronRefusal(bin); err != nil {
				return err
			}
			r, err := d.stdinRunner()
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(ctx, cronTimeout)
			defer cancel()
			_, _, err = cron.Install(ctx, r, bin)
			return err
		},
		CronRemove: func(ctx context.Context) error {
			r, err := d.stdinRunner()
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(ctx, cronTimeout)
			defer cancel()
			_, err = cron.Remove(ctx, r)
			return err
		},
		// Doctor runs the checks of `dittybag doctor` in scope with the last
		// saved config: the TUI asks the cluster only on the Health tab, and
		// the cluster checks keep their own timeouts.
		Doctor: func(ctx context.Context, scope doctor.Scope) ([]doctor.Check, error) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			dd := doctorDeps(ctx, cur(), getenv)
			dd.Scope = scope
			checks := doctor.Run(ctx, dd)
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			return checks, nil
		},
		Versions: func(ctx context.Context, tool string) ([]version.V, error) {
			t, ok := d.Catalog.Get(tool)
			if !ok {
				return nil, fmt.Errorf("unknown tool %s", tool)
			}
			return d.Source.Versions(ctx, t)
		},
	}
}
