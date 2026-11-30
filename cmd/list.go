package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/Andr0id88/kgear/internal/catalog"
	"github.com/Andr0id88/kgear/internal/config"
	"github.com/Andr0id88/kgear/internal/paths"
	"github.com/Andr0id88/kgear/internal/plan"
	"github.com/Andr0id88/kgear/internal/source"
	"github.com/Andr0id88/kgear/internal/store"
	"github.com/Andr0id88/kgear/internal/version"
)

func newListCmd(getenv func(string) string) *cobra.Command {
	var all, offline bool
	c := &cobra.Command{
		Use:   "list",
		Short: "Show the configured tools with their policy and versions",
		Long: "Show each configured tool: its policy, the active and installed versions and the newest release " +
			"its policy allows (for a pinned tool the newest stable release of its major, in parentheses, when newer). " +
			"--all adds every catalog tool and marks copies outside kgear (system). --offline skips the " +
			"release lookup and the LATEST column. Exit codes: 0 ok, 1 a lookup failed, 2 config missing or invalid.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			d, err := loadDeps(ctx, getenv)
			if err != nil {
				fmt.Fprintln(cmd.ErrOrStderr(), "kgear:", err)
				return exitError{exitFailed}
			}
			return codeErr(runList(ctx, d, all, offline, cmd.OutOrStdout(), cmd.ErrOrStderr()))
		},
	}
	c.Flags().BoolVar(&all, "all", false, "include every catalog tool, not only configured ones")
	c.Flags().BoolVar(&offline, "offline", false, "do not look up releases (no LATEST column)")
	return c
}

func newOutdatedCmd(getenv func(string) string) *cobra.Command {
	return &cobra.Command{
		Use:   "outdated",
		Short: "List configured tools with a newer release inside their policy",
		Long: "Print one line per configured tool whose policy now resolves to another version than the active " +
			"one (helm 3.19.5 -> 3.19.6), and note newer majors. Pinned tools are not listed. Changes nothing. " +
			"Exit codes: 0 ok (whether or not anything is outdated), 1 a lookup failed, 2 config missing or invalid.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			d, err := loadDeps(ctx, getenv)
			if err != nil {
				fmt.Fprintln(cmd.ErrOrStderr(), "kgear:", err)
				return exitError{exitFailed}
			}
			return codeErr(runOutdated(ctx, d, cmd.OutOrStdout(), cmd.ErrOrStderr()))
		},
	}
}

// offlineSource stands in for the release source with --offline: it reports
// no releases and fetches nothing.
type offlineSource struct{}

func (offlineSource) Versions(context.Context, catalog.Tool) ([]version.V, error) { return nil, nil }

func (offlineSource) Fetch(context.Context, catalog.Tool, version.V, catalog.Target, string, func(done, total int64)) error {
	return errors.New("offline")
}

// lookupConfig is cfg's CLIs with pins turned into tracking their minor, so
// that Observe also lists the releases of pinned tools.
func lookupConfig(cfg *config.Config) *config.Config {
	c := onlyTools(cfg, nil)
	for n, p := range cfg.CLIs {
		if p.Kind == config.Pin {
			p = config.Policy{Kind: config.TrackMinor, Major: p.Pin.Major, Minor: p.Pin.Minor}
		}
		c.CLIs[n] = p
	}
	return c
}

func runList(ctx context.Context, d *Deps, all, offline bool, stdout, stderr io.Writer) int {
	if d.CfgErr != nil {
		fmt.Fprintf(stderr, "kgear: %s\n", configMessage(d))
		return exitConfig
	}
	src := d.Source
	if offline {
		src = offlineSource{}
	}
	var sys *plan.SystemProbe
	if all {
		sys = &plan.SystemProbe{R: d.runner(), LookPath: d.sysLookPath()}
	}
	st := plan.Observe(ctx, lookupConfig(d.Cfg), d.Catalog, d.Store, src, nil, nil, nil, sys)

	names := slices.Sorted(maps.Keys(d.Cfg.CLIs))
	if all {
		names = nil
		for _, t := range d.Catalog.Tools() {
			names = append(names, t.Name)
		}
	}
	code := exitOK
	tw := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	header := "TOOL\tPOLICY\tACTIVE\tINSTALLED"
	if !offline {
		header += "\tLATEST"
	}
	fmt.Fprintln(tw, header)
	for _, n := range names {
		cs := st.CLIs[n]
		pol, configured := d.Cfg.CLIs[n]
		polText := "-"
		if configured {
			polText = policyText(pol)
		}
		row := []string{n, polText, activeText(cs), versionsText(cs.Installed)}
		if cs.Err != nil {
			fmt.Fprintf(stderr, "kgear: %s: %v\n", n, cs.Err)
			code = exitFailed
		}
		if !offline {
			latest := "-"
			switch {
			case !configured, cs.Err != nil:
			case pol.Kind == config.Pin:
				// The newest stable release of the pin's major, as the TUI
				// names it (u moves the pin there).
				inMajor := config.Policy{Kind: config.TrackLatest}
				if v, _, ok := inMajor.Resolve(cs.Available, &pol.Pin); ok && pol.Pin.Less(v) {
					latest = "(" + v.String() + ")"
				}
			default:
				if v, _, ok := pol.Resolve(cs.Available, cs.Current()); ok {
					latest = v.String()
				}
			}
			row = append(row, latest)
		}
		fmt.Fprintln(tw, strings.Join(row, "\t"))
	}
	if err := tw.Flush(); err != nil {
		return exitFailed
	}
	return code
}

// activeText is the active managed version, else a system copy's version
// marked "(system)", else "-".
func activeText(cs plan.CLIState) string {
	switch {
	case cs.Active != nil:
		return cs.Active.String()
	case cs.System != nil && cs.System.Version != nil:
		return cs.System.Version.String() + " (system)"
	case cs.System != nil:
		return "(system)"
	}
	return "-"
}

func versionsText(vs []version.V) string {
	if len(vs) == 0 {
		return "-"
	}
	s := make([]string, len(vs))
	for i, v := range vs {
		s[i] = v.String()
	}
	return strings.Join(s, ", ")
}

func runOutdated(ctx context.Context, d *Deps, stdout, stderr io.Writer) int {
	if d.CfgErr != nil {
		fmt.Fprintf(stderr, "kgear: %s\n", configMessage(d))
		return exitConfig
	}
	names := slices.Sorted(maps.Keys(d.Cfg.CLIs))
	st := plan.Observe(ctx, onlyTools(d.Cfg, names), d.Catalog, d.Store, d.Source, nil, nil, nil, nil)
	code := exitOK
	for _, n := range names {
		pol := d.Cfg.CLIs[n]
		if pol.Kind == config.Pin {
			continue
		}
		cs := st.CLIs[n]
		if cs.Err != nil {
			fmt.Fprintf(stderr, "kgear: %s: %v\n", n, cs.Err)
			code = exitFailed
			continue
		}
		target, newer, ok := pol.Resolve(cs.Available, cs.Current())
		if !ok {
			fmt.Fprintf(stderr, "kgear: %s has no release matching %s\n", n, policyText(pol))
			continue
		}
		var line string
		switch {
		case cs.Active == nil:
			line = fmt.Sprintf("%s (not installed) -> %s", n, target)
		case *cs.Active != target:
			line = fmt.Sprintf("%s %s -> %s", n, cs.Active, target)
		case newer != nil:
			line = fmt.Sprintf("%s %s", n, cs.Active)
		default:
			continue
		}
		if newer != nil {
			line += fmt.Sprintf(" (major %s available)", newer)
		}
		if left, young := plan.WaitLeft(cs, target, d.Cfg.MinAge, d.now()); young && (cs.Active == nil || *cs.Active != target) {
			line += fmt.Sprintf(" (sync waits %dd)", plan.WholeDays(left))
		}
		fmt.Fprintln(stdout, line)
	}
	return code
}

// loadCatalog is the embedded catalog, or nil when it does not load.
func loadCatalog() *catalog.Catalog {
	cat, err := catalog.Load()
	if err != nil {
		return nil
	}
	return cat
}

// completeTools lists catalog tool names starting with prefix.
func completeTools(cat *catalog.Catalog, prefix string) []string {
	if cat == nil {
		return nil
	}
	var out []string
	for _, t := range cat.Tools() {
		if strings.HasPrefix(t.Name, prefix) {
			out = append(out, t.Name)
		}
	}
	return out
}

// completeVersions suggests version arguments for tool: installed versions,
// the minors of cached releases (newest first) and latest. It reads only
// the disk: completion never waits for the network.
func completeVersions(getenv func(string) string, tool, prefix string) []string {
	cat := loadCatalog()
	if cat == nil {
		return nil
	}
	t, ok := cat.Get(tool)
	if !ok {
		return nil
	}
	p, err := paths.Resolve(getenv)
	if err != nil {
		return nil
	}
	var cands []string
	if inst, err := (store.Store{P: p}).Installed(tool); err == nil {
		for _, v := range inst {
			cands = append(cands, v.String())
		}
	}
	for _, v := range source.CachedVersions(p.Cache, t) {
		if v.IsPre() {
			continue
		}
		if m := fmt.Sprintf("%d.%d", v.Major, v.Minor); !slices.Contains(cands, m) {
			cands = append(cands, m)
		}
	}
	cands = append(cands, "latest")
	var out []string
	for _, c := range cands {
		if strings.HasPrefix(c, prefix) {
			out = append(out, c)
		}
	}
	return out
}
