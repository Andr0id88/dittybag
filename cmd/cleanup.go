package cmd

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	"github.com/charmbracelet/x/term"
	"github.com/spf13/cobra"

	"github.com/Andr0id88/kgear/internal/apply"
	"github.com/Andr0id88/kgear/internal/catalog"
	"github.com/Andr0id88/kgear/internal/config"
	"github.com/Andr0id88/kgear/internal/store"
	"github.com/Andr0id88/kgear/internal/version"
)

func newCleanupCmd() *cobra.Command {
	var dryRun, yes bool
	c := &cobra.Command{
		Use:   "cleanup",
		Short: "Remove old tool versions that are neither active, pinned nor the newest older one",
		Long: "Remove installed versions that are not active, not pinned and not the newest version older " +
			"than the active one (kept for rollback). Exit codes: 0 ok, 1 failure or no confirmation possible, " +
			"2 config missing or invalid, 3 another kgear is running.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			d, err := loadDeps(ctx, os.Getenv)
			if err != nil {
				fmt.Fprintln(cmd.ErrOrStderr(), "kgear:", err)
				return exitError{1}
			}
			if code := runCleanup(ctx, d, dryRun, yes, stdinIsTTY(), cmd.InOrStdin(), cmd.OutOrStdout(), cmd.ErrOrStderr()); code != 0 {
				return exitError{code}
			}
			return nil
		},
	}
	c.Flags().BoolVar(&dryRun, "dry-run", false, "list what would be removed and remove nothing")
	c.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask for confirmation")
	return c
}

type removal struct {
	tool catalog.Tool
	v    version.V
}

func stdinIsTTY() bool { return fileIsTerminal(os.Stdin) }

// fileIsTerminal reports whether f is a terminal; /dev/null is a character
// device but not one.
func fileIsTerminal(f *os.File) bool { return term.IsTerminal(f.Fd()) }

// confirm prints prompt and reads one line; only y or yes accepts.
func confirm(in io.Reader, out io.Writer, prompt string) bool {
	fmt.Fprint(out, prompt)
	line, _ := bufio.NewReader(in).ReadString('\n')
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return true
	}
	return false
}

// cleanupTools lists the tools to look at: every configured CLI plus any
// tool with a directory in the store, known to the catalog, sorted.
func cleanupTools(d *Deps) ([]catalog.Tool, error) {
	names := map[string]bool{}
	for n := range d.Cfg.CLIs {
		names[n] = true
	}
	ents, err := os.ReadDir(filepath.Join(d.Paths.Data, "tools"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	for _, e := range ents {
		if e.IsDir() {
			names[e.Name()] = true
		}
	}
	var out []catalog.Tool
	for n := range names {
		if t, ok := d.Catalog.Get(n); ok {
			out = append(out, t)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func runCleanup(ctx context.Context, d *Deps, dryRun, yes, tty bool, in io.Reader, stdout, stderr io.Writer) int {
	if d.CfgErr != nil {
		msg := d.CfgErr.Error()
		if errors.Is(d.CfgErr, fs.ErrNotExist) {
			msg = fmt.Sprintf("no config at %s; run kgear first to choose your tools", d.Paths.ConfigFile())
		}
		fmt.Fprintf(stderr, "kgear: %s\n", msg)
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

	code := exitOK
	var rs []removal
	tools, err := cleanupTools(d)
	if err != nil {
		fmt.Fprintf(stderr, "kgear: list installed tools: %v\n", err)
		return exitFailed
	}
	for _, t := range tools {
		inst, err := d.Store.Installed(t.Name)
		if err != nil {
			fmt.Fprintf(stderr, "kgear: %s: %v\n", t.Name, err)
			code = exitFailed
			continue
		}
		act, err := d.Store.Active(t)
		if err != nil {
			fmt.Fprintf(stderr, "kgear: %s: %v\n", t.Name, err)
			code = exitFailed
			continue
		}
		var pinned *version.V
		if pol, ok := d.Cfg.CLIs[t.Name]; ok && pol.Kind == config.Pin {
			pv := pol.Pin
			pinned = &pv
		}
		for _, v := range store.CleanupCandidates(inst, act, pinned) {
			rs = append(rs, removal{t, v})
		}
	}
	if len(rs) == 0 {
		fmt.Fprintln(stdout, "nothing to clean up")
		return code
	}
	for _, r := range rs {
		fmt.Fprintf(stdout, "%s %s\n", r.tool.Name, r.v)
	}
	if dryRun {
		fmt.Fprintf(stdout, "dry run: %s would be removed\n", versionCount(len(rs)))
		return code
	}
	if !yes {
		if !tty {
			fmt.Fprintln(stderr, "kgear: refusing to remove without confirmation on a non-interactive stdin; pass --yes")
			return exitFailed
		}
		if !confirm(in, stdout, fmt.Sprintf("Remove %s? [y/N] ", versionCount(len(rs)))) {
			fmt.Fprintln(stdout, "nothing removed")
			return code
		}
	}
	for i, r := range rs {
		if ctx.Err() != nil {
			fmt.Fprintf(stderr, "cleanup interrupted after %d of %d\n", i, len(rs))
			return exitFailed
		}
		if err := d.Store.Remove(r.tool, r.v); err != nil {
			fmt.Fprintf(stderr, "kgear: remove %s %s: %v\n", r.tool.Name, r.v, err)
			code = exitFailed
			continue
		}
		fmt.Fprintf(stdout, "removed %s %s\n", r.tool.Name, r.v)
	}
	return code
}

// versionCount is "1 version" or "N versions".
func versionCount(n int) string {
	if n == 1 {
		return "1 version"
	}
	return fmt.Sprintf("%d versions", n)
}
