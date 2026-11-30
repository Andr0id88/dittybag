package cmd

import (
	"fmt"
	"os"
	"os/signal"
	"runtime"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/Andr0id88/kgear/internal/catalog"
	"github.com/Andr0id88/kgear/internal/github"
	"github.com/Andr0id88/kgear/internal/paths"
	"github.com/Andr0id88/kgear/internal/runner"
	"github.com/Andr0id88/kgear/internal/selfupdate"
)

func newSelfUpdateCmd(v BuildInfo) *cobra.Command {
	var force bool
	c := &cobra.Command{
		Use:   "self-update",
		Short: "Replace this binary with the latest release",
		Long: "Download the latest kgear release, verify its sha256 and replace the running binary. " +
			"A stable build moves to newer stable releases only; a prerelease build (such as an rc) also takes newer prereleases. " +
			"Does nothing when already up to date. A development build is refused unless --force is given.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			fail := func(err error) error {
				fmt.Fprintln(cmd.ErrOrStderr(), "kgear:", err)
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
			fmt.Fprintf(cmd.OutOrStdout(), "updated kgear to %s\n", nv)
			return nil
		},
	}
	c.Flags().BoolVar(&force, "force", false, "update even from a development build")
	return c
}
