package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/Andr0id88/dittybag/internal/cron"
	"github.com/Andr0id88/dittybag/internal/runner"
)

func newCronCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "cron",
		Short: "Install or remove the crontab entry that runs sync",
		Args:  cobra.NoArgs,
	}
	var yes bool
	install := &cobra.Command{
		Use:   "install",
		Short: "Add a weekday `dittybag sync` entry to your crontab",
		Long: "Add one line running `dittybag sync` on weekdays at 11:10. Lines ending in `# dittybag` " +
			"are replaced; every other crontab line is left untouched.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			bin, err := executable()
			if err != nil {
				fmt.Fprintln(cmd.ErrOrStderr(), "dittybag:", err)
				return exitError{1}
			}
			code := runCronInstall(ctx, cronRunner(), bin, yes, stdinIsTTY(), cmd.InOrStdin(), cmd.OutOrStdout(), cmd.ErrOrStderr())
			if code != 0 {
				return exitError{code}
			}
			return nil
		},
	}
	install.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask for confirmation")
	remove := &cobra.Command{
		Use:   "remove",
		Short: "Remove dittybag's crontab entry",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			if code := runCronRemove(ctx, cronRunner(), cmd.OutOrStdout(), cmd.ErrOrStderr()); code != 0 {
				return exitError{code}
			}
			return nil
		},
	}
	c.AddCommand(install, remove)
	return c
}

func cronRunner() runner.StdinRunner { return runner.New() }

// executable is executablePath; tests replace it.
var executable = executablePath

// executablePath is the running binary with symlinks resolved.
func executablePath() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(exe)
}

// ephemeralBin reports whether bin lives where a build or the OS throws
// files away (go run, go test, /tmp).
func ephemeralBin(bin string) bool {
	if strings.Contains(bin, "/go-build") {
		return true
	}
	bin = filepath.Clean(bin)
	// On macOS TMPDIR is /var/folders/.../T/ and /var links to /private/var:
	// match both the spelling from the environment and the resolved one.
	tmp := filepath.Clean(os.TempDir())
	roots := []string{tmp}
	if r, err := filepath.EvalSymlinks(tmp); err == nil {
		roots = append(roots, r)
	}
	for _, r := range roots {
		if strings.HasPrefix(bin, r+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// cronRefusal is why bin must not go into the crontab, or nil.
func cronRefusal(bin string) error {
	if ephemeralBin(bin) {
		return fmt.Errorf("%s is a temporary build; a cron entry for it would break. Install dittybag first (install.sh) and run cron install from there", bin)
	}
	if strings.ContainsAny(bin, "\n\r") {
		return errors.New("binary path contains a line break")
	}
	return nil
}

func runCronInstall(ctx context.Context, r runner.StdinRunner, bin string, yes, tty bool, in io.Reader, stdout, stderr io.Writer) int {
	if err := cronRefusal(bin); err != nil {
		fmt.Fprintln(stderr, "dittybag:", err)
		return exitFailed
	}
	tab, err := cron.Read(ctx, r)
	if err != nil {
		fmt.Fprintf(stderr, "dittybag: read crontab: %v\n", err)
		return exitFailed
	}
	if cron.Apply(tab, bin) == tab {
		fmt.Fprintln(stdout, "crontab already up to date")
		return exitOK
	}
	for _, l := range cron.Lines(tab) {
		fmt.Fprintf(stdout, "replace: %s\n", l)
	}
	fmt.Fprintf(stdout, "add:     %s\n", cron.Line(bin))
	if !yes {
		if !tty {
			fmt.Fprintln(stderr, "dittybag: refusing to edit the crontab without confirmation on a non-interactive stdin; pass --yes")
			return exitFailed
		}
		if !confirm(in, stdout, "Update your crontab? [y/N] ") {
			fmt.Fprintln(stdout, "crontab unchanged")
			return exitOK
		}
	}
	if _, _, err := cron.Install(ctx, r, bin); err != nil {
		fmt.Fprintf(stderr, "dittybag: %v\n", err)
		return exitFailed
	}
	fmt.Fprintln(stdout, "crontab updated")
	return exitOK
}

func runCronRemove(ctx context.Context, r runner.StdinRunner, stdout, stderr io.Writer) int {
	tab, err := cron.Read(ctx, r)
	if err != nil {
		fmt.Fprintf(stderr, "dittybag: read crontab: %v\n", err)
		return exitFailed
	}
	lines := cron.Lines(tab)
	changed, err := cron.Remove(ctx, r)
	if err != nil {
		fmt.Fprintf(stderr, "dittybag: %v\n", err)
		return exitFailed
	}
	if !changed {
		fmt.Fprintln(stdout, "no dittybag entry in crontab")
		return exitOK
	}
	for _, l := range lines {
		fmt.Fprintf(stdout, "removed: %s\n", l)
	}
	return exitOK
}
