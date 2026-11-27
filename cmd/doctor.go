package cmd

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/Andr0id88/dittybag/internal/apply"
	"github.com/Andr0id88/dittybag/internal/cron"
	"github.com/Andr0id88/dittybag/internal/doctor"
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
				fmt.Fprintln(cmd.ErrOrStderr(), "dittybag:", err)
				return exitError{1}
			}
			if d.CfgErr != nil {
				fmt.Fprintf(cmd.ErrOrStderr(), "dittybag: %v\n", d.CfgErr)
				return exitError{exitConfig}
			}
			checks := doctor.Run(ctx, doctorDeps(d, os.Getenv))
			renderChecks(cmd.OutOrStdout(), checks, stdoutIsTTY())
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
func doctorDeps(d *Deps, getenv func(string) string) doctor.Deps {
	r := d.runner()
	return doctor.Deps{
		P: d.Paths, Getenv: getenv, Store: d.Store, Catalog: d.Catalog, Config: d.Cfg, R: r,
		Cron: func() (string, error) {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			tab, err := cron.Read(ctx, r)
			if err != nil {
				return "", err
			}
			line, _ := cron.Find(tab)
			return line, nil
		},
		Summary: func() (*apply.Summary, error) { return apply.ReadSummary(d.Paths) },
		Now:     time.Now,
		Kubectl: d.existingBin("kubectl"), Talosctl: d.existingBin("talosctl"),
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

func stdoutIsTTY() bool {
	fi, err := os.Stdout.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

// renderChecks prints `STATUS  name  detail` aligned, with an indented fix
// line under each check that has one. Colour only when asked for.
func renderChecks(w io.Writer, checks []doctor.Check, colour bool) {
	var buf bytes.Buffer
	tw := tabwriter.NewWriter(&buf, 0, 0, 2, ' ', 0)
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
