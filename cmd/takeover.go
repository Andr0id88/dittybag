package cmd

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/Andr0id88/dittybag/internal/takeover"
)

func newTakeoverCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "takeover",
		Short: "Print the commands that retire system copies of managed tools",
		Long: "Print the commands that remove copies of managed tools outside dittybag (manual installs, " +
			"distro and Homebrew packages) and, when needed, the PATH line. takeover only prints: it never " +
			"runs sudo or removes anything. Exit codes: 0 ok, 1 a read failed, 2 config missing or invalid.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			d, err := loadDeps(ctx, os.Getenv)
			if err != nil {
				fmt.Fprintln(cmd.ErrOrStderr(), "dittybag:", err)
				return exitError{exitFailed}
			}
			if code := runTakeover(ctx, d, os.Getenv, cmd.OutOrStdout(), cmd.ErrOrStderr()); code != 0 {
				return exitError{code}
			}
			return nil
		},
	}
}

// runTakeover prints the takeover plan. Owner probes that fail are noted in
// the output; a directory or store that cannot be read is an error.
func runTakeover(ctx context.Context, d *Deps, getenv func(string) string, stdout, stderr io.Writer) int {
	if d.CfgErr != nil {
		fmt.Fprintf(stderr, "dittybag: %s\n", configMessage(d))
		return exitConfig
	}
	p, err := buildTakeover(ctx, d, getenv)
	if err != nil {
		fmt.Fprintln(stderr, "dittybag:", err)
		return exitFailed
	}
	fmt.Fprint(stdout, takeover.Render(p))
	for _, r := range p.Unreadable {
		fmt.Fprintf(stderr, "dittybag: could not read %s: %v\n", r.Dir, r.Err)
	}
	if len(p.Unreadable) > 0 {
		return exitFailed // the plan may be missing copies
	}
	return exitOK
}

// buildTakeover is the takeover plan with every copy's owner probed
// through the guarded runner.
func buildTakeover(ctx context.Context, d *Deps, getenv func(string) string) (takeover.Plan, error) {
	env := takeoverEnv(d, getenv)
	sys := takeover.System{GOOS: runtime.GOOS, Home: d.Paths.Home, Ostree: d.ostree()}
	env.Owner = takeover.SystemOwner(d.runner(), sys, d.lookPath())
	return takeover.Build(ctx, env)
}

// takeoverHint is what the TUI says after an apply: the copies that shadow
// managed tools today and whether PATH still misses the bin dir. A read
// error only hides what could not be read.
func takeoverHint(d *Deps, getenv func(string) string) (int, bool) {
	p, err := takeover.Find(takeoverEnv(d, getenv))
	if err != nil {
		return 0, false // the hint is optional; takeover itself reports the error
	}
	return p.Shadowing(), p.PathStep != nil
}

// ostree reports whether this is an rpm-ostree system, where packages are
// removed with rpm-ostree instead of dnf.
func (d *Deps) ostree() bool {
	if d.Ostree != nil {
		return *d.Ostree
	}
	_, err := os.Stat("/run/ostree-booted")
	return err == nil
}

// takeoverEnv is the plan's view of d, without an owner probe.
func takeoverEnv(d *Deps, getenv func(string) string) takeover.Env {
	return takeover.Env{
		Path: getenv("PATH"), Home: d.Paths.Home, Bin: d.Paths.Bin, Shell: getenv("SHELL"), GOOS: runtime.GOOS,
		Store: d.Store, Catalog: d.Catalog, Config: d.Cfg,
	}
}
