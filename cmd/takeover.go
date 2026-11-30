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
	env := takeoverEnv(d, getenv)
	env.Owner = takeover.SystemOwner(d.runner(), d.lookPath())
	p, err := takeover.Build(ctx, env)
	if err != nil {
		fmt.Fprintln(stderr, "dittybag:", err)
		return exitFailed
	}
	fmt.Fprint(stdout, takeover.Render(p))
	return exitOK
}

// takeoverEnv is the plan's view of d, without an owner probe.
func takeoverEnv(d *Deps, getenv func(string) string) takeover.Env {
	return takeover.Env{
		Path: getenv("PATH"), Home: d.Paths.Home, Bin: d.Paths.Bin, Shell: getenv("SHELL"), GOOS: runtime.GOOS,
		Store: d.Store, Catalog: d.Catalog, Config: d.Cfg,
	}
}
