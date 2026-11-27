package cmd

import (
	"fmt"
	"os"
	"os/signal"
	"runtime"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/Andr0id88/dittybag/internal/catalog"
	"github.com/Andr0id88/dittybag/internal/github"
	"github.com/Andr0id88/dittybag/internal/paths"
	"github.com/Andr0id88/dittybag/internal/runner"
	"github.com/Andr0id88/dittybag/internal/selfupdate"
)

func newSelfUpdateCmd(v BuildInfo) *cobra.Command {
	var force bool
	c := &cobra.Command{
		Use:   "self-update",
		Short: "Replace this binary with the latest release",
		Long: "Download the latest dittybag release, verify its sha256 and replace the running binary. " +
			"Does nothing when already up to date. A development build is refused unless --force is given.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			fail := func(err error) error {
				fmt.Fprintln(cmd.ErrOrStderr(), "dittybag:", err)
				return exitError{1}
			}
			p, err := paths.Resolve(os.Getenv)
			if err != nil {
				return fail(err)
			}
			exe, err := executablePath()
			if err != nil {
				return fail(err)
			}
			hc := newHTTPClient()
			gh := &github.Client{HTTP: hc, Token: github.TokenFrom(ctx, os.Getenv, runner.New()), CacheDir: p.Cache}
			tg := catalog.Target{OS: runtime.GOOS, Arch: runtime.GOARCH}
			nv, err := selfupdate.Update(ctx, gh, hc, p, selfUpdateVersion(v), exe, tg, force, "")
			if err != nil {
				return fail(err)
			}
			if nv == "" {
				fmt.Fprintln(cmd.OutOrStdout(), "already up to date")
				return nil
			}
			fmt.Fprintf(cmd.OutOrStdout(), "updated dittybag to %s\n", nv)
			return nil
		},
	}
	c.Flags().BoolVar(&force, "force", false, "update even from a development build")
	return c
}
