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

	"github.com/Andr0id88/kgear/internal/adopt"
	"github.com/Andr0id88/kgear/internal/apply"
	"github.com/Andr0id88/kgear/internal/config"
	"github.com/Andr0id88/kgear/internal/cron"
	"github.com/Andr0id88/kgear/internal/doctor"
	"github.com/Andr0id88/kgear/internal/helm"
	"github.com/Andr0id88/kgear/internal/krew"
	"github.com/Andr0id88/kgear/internal/plan"
	"github.com/Andr0id88/kgear/internal/probe"
	"github.com/Andr0id88/kgear/internal/runner"
	"github.com/Andr0id88/kgear/internal/source"
	"github.com/Andr0id88/kgear/internal/takeover"
	"github.com/Andr0id88/kgear/internal/tui"
	"github.com/Andr0id88/kgear/internal/uiprefs"
	"github.com/Andr0id88/kgear/internal/version"
)

// isTerminal reports whether stdout is a terminal; tests replace it.
var isTerminal = stdoutIsTTY

// runTUI is `kgear` without a subcommand.
func runTUI(cmd *cobra.Command, v BuildInfo) error {
	stderr := cmd.ErrOrStderr()
	if !isTerminal() {
		fmt.Fprintln(stderr, "kgear: the interactive screen needs a terminal.")
		fmt.Fprintln(stderr, "Run `kgear sync` to update the configured tools without one, or `kgear --help` for all commands.")
		return exitError{exitConfig}
	}
	ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	d, err := loadDeps(ctx, os.Getenv)
	if err != nil {
		fmt.Fprintln(stderr, "kgear:", err)
		return exitError{exitFailed}
	}
	themeFlag, _ := cmd.Flags().GetString("theme")
	noMouse, _ := cmd.Flags().GetBool("no-mouse")
	ui, err := uiSettings(d.Paths.UIFile(), themeFlag, noMouse, os.Getenv)
	if err != nil {
		fmt.Fprintln(stderr, "kgear:", err)
		return exitError{exitConfig}
	}
	var adopted []string
	firstRun, err := isFirstRun(d.CfgErr)
	if err != nil {
		fmt.Fprintln(stderr, "kgear:", err)
		return exitError{exitConfig}
	}
	if firstRun {
		fmt.Fprintln(stderr, startMessage(ui.welcomeSeen))
		var cfg *config.Config
		cfg, adopted, err = adoptMachine(ctx, d)
		if err == nil {
			d, err = deps(ctx, d.Paths, cfg, os.Getenv)
		}
		if err != nil {
			fmt.Fprintln(stderr, "kgear:", err)
			return exitError{exitFailed}
		}
	}
	td := withUI(tuiDeps(ctx, d, firstRun, adopted), ui, d.Paths.UIFile())
	td.Version = tuiVersion(v)
	td.Mouse = ui.mouse
	td.Theme, td.NoColor, td.Notice = ui.theme, ui.noColor, ui.notice
	td.SaveTheme = saveTheme(d.Paths.UIFile())
	td.Open = browserOpener(d.runner(), runtime.GOOS, os.Getenv, d.lookPath())
	final, err := tea.NewProgram(tui.New(td), tea.WithContext(ctx)).Run()
	if err != nil && !errors.Is(err, tea.ErrProgramKilled) {
		fmt.Fprintln(stderr, "kgear:", err)
		return exitError{exitFailed}
	}
	// Recorded here as well, from the final model: q or ctrl+c on the
	// welcome ends the program before a save off the UI loop could run.
	recordWelcome(final, d.Paths.UIFile())
	// The alt screen is closed now: a line printed here stays visible.
	if fm, ok := final.(tui.Model); ok && err == nil {
		printExitHint(cmd.OutOrStdout(), d, fm.Saved(), os.Getenv)
	}
	return nil
}

// startMessage is what a start without a config says while it looks for
// installed tools: a first run until the welcome was seen, then that
// nothing is saved yet.
func startMessage(welcomeSeen bool) string {
	if welcomeSeen {
		return "No saved selection yet: looking for tools on this machine..."
	}
	return "First run: looking for tools already on this machine..."
}

// withUI adds what ui.yaml decides about the start to td: whether the
// welcome was seen, and how to record that it was.
func withUI(td tui.Deps, ui uiPrefs, uiFile string) tui.Deps {
	td.WelcomeSeen = ui.welcomeSeen
	td.SaveWelcomeSeen = saveWelcomeSeen(uiFile)
	return td
}

// saveWelcomeSeen records in ui.yaml that the welcome was dismissed,
// keeping the rest of the file. An unreadable file is left alone.
func saveWelcomeSeen(path string) func() error {
	return func() error {
		uiFileMu.Lock()
		defer uiFileMu.Unlock()
		p, err := uiprefs.Load(path)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return errors.New("ui.yaml is unreadable, so it was left as it is")
		}
		if p.WelcomeSeen {
			return nil
		}
		p.WelcomeSeen = true
		return uiprefs.Save(path, p)
	}
}

// recordWelcome stores welcomeSeen when the session showed the welcome.
// A failure is ignored: the welcome then shows once more.
func recordWelcome(final tea.Model, uiFile string) {
	if fm, ok := final.(tui.Model); ok && fm.WelcomeShown() {
		_ = saveWelcomeSeen(uiFile)()
	}
}

// nothingSaved is the exit line when no config is on disk.
const nothingSaved = "Nothing was saved. Run kgear and press w to keep this selection, or s to apply it."

// printExitHint tells the user, after the TUI exits, that nothing was
// saved (no config on disk) and that old copies still shadow managed
// tools. It only lists directories (takeover.Find): no owner is probed. A
// read error prints nothing; takeover reports it.
func printExitHint(w io.Writer, d *Deps, cfg *config.Config, getenv func(string) string) {
	if _, err := os.Stat(d.Paths.ConfigFile()); errors.Is(err, fs.ErrNotExist) {
		fmt.Fprintln(w, nothingSaved)
	}
	if n, _ := takeoverHint(d.withConfig(cfg), getenv); n > 0 {
		fmt.Fprintln(w, "Old copies still shadow managed tools: run kgear takeover")
	}
}

// mouseOn reports whether the TUI reports the mouse: --no-mouse or
// KGEAR_NO_MOUSE (any value but 0 turns it off, 0 on) decide, else the
// saved preference, else on. Off leaves text selection to the terminal.
func mouseOn(noMouse bool, getenv func(string) string, pref *bool) bool {
	if noMouse {
		return false
	}
	if v := getenv("KGEAR_NO_MOUSE"); v != "" {
		return v == "0"
	}
	if pref != nil {
		return *pref
	}
	return true
}

// uiPrefs is how the TUI looks and listens, resolved from the flags, the
// environment and ui.yaml.
type uiPrefs struct {
	theme   string
	noColor bool
	mouse   bool
	notice  string // a ui.yaml that could not be used, for the status line
	// welcomeSeen: the first-run welcome was dismissed before.
	welcomeSeen bool
}

// uiSettings resolves the theme and the mouse. ui.yaml is never fatal: a
// broken file or an unknown theme in it is a notice and the defaults
// apply. An unknown --theme or KGEAR_THEME is an error.
func uiSettings(path, themeFlag string, noMouse bool, getenv func(string) string) (uiPrefs, error) {
	var out uiPrefs
	p, err := uiprefs.Load(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		out.notice = "ui.yaml ignored: " + oneLine(err.Error())
		p = uiprefs.Prefs{}
	}
	theme, notice, err := tui.ResolveTheme(themeFlag, getenv("KGEAR_THEME"), p.Theme, getenv("NO_COLOR"))
	if err != nil {
		return uiPrefs{}, err
	}
	if out.notice == "" {
		out.notice = notice
	}
	out.theme, out.noColor = theme, getenv("NO_COLOR") != ""
	out.mouse = mouseOn(noMouse, getenv, p.Mouse)
	out.welcomeSeen = p.WelcomeSeen
	return out, nil
}

// uiFileMu serialises the read-modify-write saves of ui.yaml: the theme
// and the welcome are saved off the UI loop and may overlap.
var uiFileMu sync.Mutex

// saveTheme stores the theme T picks in ui.yaml, keeping the rest of the
// file. A file that cannot be read is left alone: the theme then lasts
// for the session only.
func saveTheme(path string) func(string) error {
	return func(name string) error {
		uiFileMu.Lock()
		defer uiFileMu.Unlock()
		p, err := uiprefs.Load(path)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return errors.New("ui.yaml is unreadable, so it was left as it is")
		}
		p.Theme = name
		return uiprefs.Save(path, p)
	}
}

// oneLine folds whitespace, line breaks included, into single spaces.
func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// browserOpener opens a web URL with xdg-open (Linux and the BSDs, only with
// a display) or open (macOS), started detached through the guarded runner:
// it returns once the opener exits or has run for half a second, so a
// browser it keeps in the foreground holds nothing up. An opener that fails
// at once, and any other case, is an error, and the TUI shows and copies
// the URL instead.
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
// as `kgear version`.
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
// skips paths resolving into kgear's tools dir, so a system copy behind the bin dir is found.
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
	// baseline is the config this session expects on disk: as loaded, as
	// last saved or reloaded; nil on a first run, when there is none.
	baseline := d.Cfg
	if firstRun {
		baseline = nil
	}
	cfgPath := d.Paths.ConfigFile()
	// onDisk reads the config now; nil when there is none.
	onDisk := func() (*config.Config, error) {
		cfg, err := config.Load(cfgPath)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		if err == nil {
			err = cfg.Validate(func(n string) bool { _, ok := d.Catalog.Get(n); return ok })
		}
		return cfg, err
	}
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
		Apply: func(ctx context.Context, p plan.Plan, on func(apply.Event)) (apply.Result, error) {
			unlock, err := apply.Lock(d.Paths)
			if err != nil {
				return apply.Result{}, err
			}
			defer unlock()
			return apply.Execute(ctx, cur().applyEnv(), p, on), nil
		},
		// SaveConfig writes under the sync lock, and only over the config
		// this session expects: a change saved meanwhile by `kgear use`
		// or a hand edit is never overwritten (r reloads it).
		SaveConfig: func(cfg *config.Config) error {
			unlock, err := apply.Lock(d.Paths)
			if err != nil {
				return err
			}
			defer unlock()
			mu.Lock()
			defer mu.Unlock()
			disk, err := onDisk()
			if err != nil || !config.Equal(disk, baseline) {
				return tui.ErrConfigChanged
			}
			if err := config.Save(cfgPath, cfg); err != nil {
				return err
			}
			current, baseline = cfg, cfg
			return nil
		},
		LoadConfig: func() (*config.Config, bool, error) {
			disk, err := onDisk()
			if err != nil {
				return nil, false, err
			}
			mu.Lock()
			defer mu.Unlock()
			return disk, !config.Equal(disk, baseline), nil
		},
		AdoptConfig: func(cfg *config.Config) {
			mu.Lock()
			defer mu.Unlock()
			baseline = cfg
			if cfg != nil {
				current = cfg
			}
		},
		LastSync: func() (*apply.Summary, error) { return apply.ReadSummary(d.Paths) },
		Takeover: func(context.Context) (int, bool) { return takeoverHint(cur(), getenv) },
		// TakeoverPlan probes owners like `kgear takeover`; the TUI only
		// shows and copies the block.
		TakeoverPlan: func(ctx context.Context) (takeover.Block, error) {
			p, err := buildTakeover(ctx, cur(), getenv)
			if err != nil {
				return takeover.Block{}, err
			}
			return takeover.RenderBlock(p), nil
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
		// CronInstall and CronRemove are `kgear cron install --yes` and
		// `cron remove`: only the kgear line changes.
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
		// Doctor runs the checks of `kgear doctor` in scope with the last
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
		// Released reads the dates Versions left in the release cache.
		Released: func(tool string) map[version.V]time.Time {
			t, ok := d.Catalog.Get(tool)
			if !ok {
				return nil
			}
			return source.CachedDates(d.Paths.Cache, t)
		},
	}
}
