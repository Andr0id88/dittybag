package cmd

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/charmbracelet/x/term"
	"github.com/spf13/cobra"

	"github.com/Andr0id88/kgear/internal/apply"
	"github.com/Andr0id88/kgear/internal/catalog"
	"github.com/Andr0id88/kgear/internal/cron"
	"github.com/Andr0id88/kgear/internal/doctor"
	"github.com/Andr0id88/kgear/internal/runner"
	"github.com/Andr0id88/kgear/internal/store"
)

func newDoctorCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "doctor",
		Short: "Report problems with PATH, cron, sync and cluster version skew",
		Long: "Report problems with a one-line fix each. doctor is read-only: it never changes anything. " +
			"Exit code 1 when a check fails; warnings and unreachable checks exit 0.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			d, err := loadDeps(ctx, os.Getenv)
			if err != nil {
				fmt.Fprintln(cmd.ErrOrStderr(), "kgear:", err)
				return exitError{1}
			}
			checks := doctor.Run(ctx, doctorDeps(ctx, d, os.Getenv))
			renderChecks(cmd.OutOrStdout(), checks, wantColour(os.Getenv, stdoutIsTTY()))
			for _, c := range checks {
				if c.Status == doctor.FAIL {
					return exitError{1}
				}
			}
			return nil
		},
	}
}

// doctorDeps wires the production dependencies of the checks.
func doctorDeps(ctx context.Context, d *Deps, getenv func(string) string) doctor.Deps {
	r := d.runner()
	if d.CfgErr != nil {
		// No usable config: run the checks that do not need it.
		cat, _ := catalog.Load()
		kubectl, _ := exec.LookPath("kubectl")
		return doctor.Deps{
			P: d.Paths, Getenv: getenv, Store: store.Store{P: d.Paths}, Catalog: cat, R: r,
			ConfigErr: d.CfgErr, Cron: cronLine(ctx, r),
			Summary: func() (*apply.Summary, error) { return apply.ReadSummary(d.Paths) },
			Now:     time.Now, Kubectl: kubectl,
		}
	}
	return doctor.Deps{
		P: d.Paths, Getenv: getenv, Store: d.Store, Catalog: d.Catalog, Config: d.Cfg, R: r,
		Cron:    cronLine(ctx, r),
		Summary: func() (*apply.Summary, error) { return apply.ReadSummary(d.Paths) },
		Now:     time.Now,
		Kubectl: d.existingBin("kubectl"), Talosctl: d.existingBin("talosctl"),
	}
}

// cronLine reads kgear's crontab line using the command's context.
func cronLine(ctx context.Context, r runner.Runner) func() (string, error) {
	return func() (string, error) {
		ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		tab, err := cron.Read(ctx, r)
		if err != nil {
			return "", err
		}
		line, _ := cron.Find(tab)
		return line, nil
	}
}

// existingBin is resolveBin restricted to files that exist; "" otherwise.
func (d *Deps) existingBin(name string) string {
	p := d.resolveBin(name)
	if p == "" {
		return ""
	}
	if _, err := os.Stat(p); err != nil {
		return ""
	}
	return p
}

// stdoutIsTTY reports whether stdout is a terminal (not merely a character
// device such as /dev/null).
func stdoutIsTTY() bool { return term.IsTerminal(os.Stdout.Fd()) }

// wantColour reports whether to colour command output: only on a
// terminal, and not when NO_COLOR is set to anything (https://no-color.org).
func wantColour(getenv func(string) string, tty bool) bool {
	return tty && getenv("NO_COLOR") == ""
}

// renderChecks prints `STATUS  name  detail` aligned, with an indented fix
// line under each check that has one. Colour only when asked for.
func renderChecks(w io.Writer, checks []doctor.Check, colour bool) {
	var buf bytes.Buffer
	tw := tabwriter.NewWriter(&buf, 0, 0, 2, ' ', 0)
	oneLine := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	checks = append([]doctor.Check(nil), checks...)
	for i := range checks {
		checks[i].Detail = oneLine(checks[i].Detail)
		checks[i].Fix = oneLine(checks[i].Fix)
	}
	for _, c := range checks {
		fmt.Fprintf(tw, "%s\t%s\t%s\n", c.Status, c.Name, c.Detail)
	}
	tw.Flush()
	// The table is aligned on its own; fix lines are interleaved afterwards
	// so they do not break the columns.
	rows := strings.SplitAfter(buf.String(), "\n")
	for i, c := range checks {
		line := rows[i]
		if colour {
			if code := statusColour(c.Status); code != "" {
				line = code + string(c.Status) + "\x1b[0m" + strings.TrimPrefix(line, string(c.Status))
			}
		}
		fmt.Fprint(w, line)
		if c.Fix != "" {
			fmt.Fprintf(w, "  fix: %s\n", c.Fix)
		}
	}
}

func statusColour(s doctor.Status) string {
	switch s {
	case doctor.OK:
		return "\x1b[32m"
	case doctor.WARN:
		return "\x1b[33m"
	case doctor.FAIL:
		return "\x1b[31m"
	case doctor.UNREACHABLE:
		return "\x1b[35m"
	}
	return ""
}
