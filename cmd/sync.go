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
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/Andr0id88/kgear/internal/apply"
	"github.com/Andr0id88/kgear/internal/plan"
	"github.com/Andr0id88/kgear/internal/version"
)

func newSyncCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "sync",
		Short: "Bring every configured tool up to date (headless, for cron)",
		Long: "Bring every configured tool up to date. Prints one line per change on stdout, " +
			"errors on stderr. Exit codes: 0 ok, 1 one or more items failed, 2 config missing or invalid, 3 another kgear is running.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			d, err := loadDeps(ctx, os.Getenv)
			if err != nil {
				fmt.Fprintln(cmd.ErrOrStderr(), "kgear:", err)
				return exitError{1}
			}
			if code := runSync(ctx, d, cmd.OutOrStdout(), cmd.ErrOrStderr()); code != 0 {
				return exitError{code}
			}
			return nil
		},
	}
}

// Exit codes of sync.
const (
	exitOK     = 0
	exitFailed = 1
	exitConfig = 2
	exitLocked = 3
)

// runSync observes, plans and executes. It prints one line per change on
// stdout (plain text, never colour or a spinner) and every problem on stderr.
func runSync(ctx context.Context, d *Deps, stdout, stderr io.Writer) int {
	if d.CfgErr != nil {
		msg := configMessage(d)
		fmt.Fprintf(stderr, "kgear: %s\n", msg)
		// Record the failure so the summary never claims an older success.
		sum := apply.Summary{At: time.Now().UTC(), Failures: 1, Errors: []string{msg}}
		if prev, _ := apply.ReadSummary(d.Paths); prev != nil {
			sum.Notices = prev.Notices
		}
		if err := apply.WriteSummary(d.Paths, sum); err != nil {
			fmt.Fprintf(stderr, "kgear: write summary: %v\n", err)
		}
		return exitConfig
	}
	unlock, err := apply.Lock(d.Paths)
	if errors.Is(err, apply.ErrLocked) {
		fmt.Fprintln(stderr, "kgear: another kgear is running")
		return exitLocked
	}
	if err != nil {
		fmt.Fprintf(stderr, "kgear: lock: %v\n", err)
		return exitFailed
	}
	defer unlock()

	look := d.LookPath
	if look == nil {
		look = exec.LookPath
	}
	// Observe runs krew and helm now, so it needs binaries that exist; the
	// managed ones may only be installed by this run. System copies are not
	// probed: only the TUI shows them, and cron should not run every tool.
	st := plan.Observe(ctx, d.Cfg, d.Catalog, d.Store, d.Source, observableKrew(d), observableHelm(d), look, nil)
	// minAge holds new releases back here, and only here: a manual
	// install, the TUI and `kgear use` take what the user picked.
	st, held := plan.HoldYoung(d.Cfg, st, d.now())
	p := plan.Build(d.Cfg, st, plan.Sync, plan.Removals{})
	p.Notices = append(p.Notices, held...)

	var errs []string
	fail := func(msg string) {
		errs = append(errs, msg)
		fmt.Fprintln(stderr, "kgear:", msg)
	}
	for _, e := range p.Errors {
		fail(e.Error())
	}
	res, changes := executePrinted(ctx, d.applyEnv(), p, stdout)
	// A notice is printed once, when it first appears; the summary
	// remembers it. A held-back release counts down daily but is said once.
	prev, _ := apply.ReadSummary(d.Paths)
	for _, n := range p.Notices {
		if prev == nil || !slices.ContainsFunc(prev.Notices, func(o string) bool { return plan.NoticeKey(o) == plan.NoticeKey(n) }) {
			fmt.Fprintln(stdout, n)
		}
	}
	for _, f := range res.Failed {
		fail(fmt.Sprintf("%s: %v", describeFailed(f.Action), f.Err))
	}

	code := exitOK
	if len(errs) > 0 {
		code = exitFailed
	}
	sum := apply.Summary{At: time.Now().UTC(), Changes: changes, Failures: len(errs), Errors: errs, Notices: p.Notices}
	if err := apply.WriteSummary(d.Paths, sum); err != nil {
		fmt.Fprintf(stderr, "kgear: write summary: %v\n", err)
		code = exitFailed
	}
	return code
}

// applyEnv is what the executor needs from d.
func (d *Deps) applyEnv() apply.Env {
	return apply.Env{
		Store: d.Store, Source: d.Source, Catalog: d.Catalog, Krew: d.Krew, Helm: d.Helm,
		Bootstrap: d.Bootstrap, Target: d.Target,
	}
}

// executePrinted runs p and prints one line per change on stdout, as sync
// does. It returns the result and the number of lines printed.
func executePrinted(ctx context.Context, env apply.Env, p plan.Plan, stdout io.Writer) (apply.Result, int) {
	lines := newLinePrinter(stdout)
	res := apply.Execute(ctx, env, p, lines.event)
	lines.flush()
	return res, lines.n
}

// configMessage explains d.CfgErr in one line.
func configMessage(d *Deps) string {
	if errors.Is(d.CfgErr, fs.ErrNotExist) {
		return fmt.Sprintf("no config at %s; run kgear first to choose your tools", d.Paths.ConfigFile())
	}
	return d.CfgErr.Error()
}

// describeFailed names a failed action in plain words for stderr, which is
// what cron mails: "install kubectl 1.34.2", "add helm repo x".
func describeFailed(a plan.Action) string {
	switch a.Kind {
	case plan.InstallCLI:
		return fmt.Sprintf("install %s %s", a.Name, a.To)
	case plan.SwitchCLI:
		return fmt.Sprintf("switch %s to %s", a.Name, a.To)
	case plan.RemoveCLI:
		return fmt.Sprintf("remove %s %s", a.Name, a.To)
	case plan.DeactivateCLI:
		return "deactivate " + a.Name
	case plan.MoveAside:
		return fmt.Sprintf("move aside %s", a.From)
	case plan.BootstrapKrew:
		return "install krew"
	case plan.KrewUpdateIndex:
		return "update krew index"
	case plan.KrewInstall:
		return "install krew plugin " + a.Name
	case plan.KrewUpgradeAll:
		return "upgrade krew plugins"
	case plan.KrewUninstall:
		return "uninstall krew plugin " + a.Name
	case plan.HelmRepoAdd:
		return "add helm repo " + a.Name
	case plan.HelmRepoRemove:
		return "remove helm repo " + a.Name
	case plan.HelmRepoUpdate:
		return "update helm repos"
	case plan.HelmPluginInstall:
		return "install helm plugin " + a.Name
	case plan.HelmPluginUpdate:
		return "update helm plugin " + a.Name
	case plan.HelmPluginUninstall:
		return "uninstall helm plugin " + a.Name
	}
	return strings.TrimSpace(string(a.Kind) + " " + a.Name)
}

// linePrinter turns executed actions into the lines sync prints. An
// InstallCLI followed by the SwitchCLI of the same tool is one change, so
// they are merged: "installed k9s 0.50.7" for a first install, "upgraded k9s
// 0.50.6 -> 0.50.7" for a newer version.
type linePrinter struct {
	w       io.Writer
	pending *plan.Action // a successful InstallCLI waiting for its switch
	n       int          // lines printed
}

func newLinePrinter(w io.Writer) *linePrinter { return &linePrinter{w: w} }

func (l *linePrinter) print(s string) {
	fmt.Fprintln(l.w, s)
	l.n++
}

func (l *linePrinter) flush() {
	if l.pending != nil {
		l.print(l.pending.String())
		l.pending = nil
	}
}

// event prints from Finished events, which arrive in plan order.
func (l *linePrinter) event(e apply.Event) {
	if e.Kind == apply.Finished {
		l.progress(e.Action, e.Err)
	}
}

func (l *linePrinter) progress(a plan.Action, err error) {
	if p := l.pending; p != nil && err == nil && a.Kind == plan.SwitchCLI && a.Name == p.Name {
		l.pending = nil
		if a.From == "" {
			l.print(p.String())
		} else {
			l.print(switchLine(a))
		}
		return
	}
	if p := l.pending; p != nil && err != nil && a.Kind == plan.SwitchCLI && a.Name == p.Name {
		l.pending = nil // installed but not activated: no success line, only the error
		return
	}
	l.flush()
	switch {
	case err != nil: // reported on stderr once the run is over
	case a.Kind == plan.InstallCLI:
		l.pending = &a
	case a.Kind == plan.SwitchCLI:
		l.print(switchLine(a))
	default:
		l.print(a.String())
	}
}

// switchLine says "upgraded" when the target is newer than the active version.
func switchLine(a plan.Action) string {
	from, err1 := version.Parse(a.From)
	to, err2 := version.Parse(a.To)
	if err1 == nil && err2 == nil && from.Less(to) {
		return fmt.Sprintf("upgraded %s %s -> %s", a.Name, a.From, a.To)
	}
	return a.String()
}
