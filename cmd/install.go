package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/Andr0id88/dittybag/internal/config"
	"github.com/Andr0id88/dittybag/internal/plan"
)

func newInstallCmd(getenv func(string) string) *cobra.Command {
	var takeOver bool
	c := &cobra.Command{
		Use:   "install <tool>[@<version>]...",
		Short: "Add tools to the config and install them",
		Long: "Add each tool to the config and install it. Without a version a new tool tracks the latest " +
			"release and a configured tool keeps its policy; @MAJOR.MINOR.PATCH pins, @MAJOR.MINOR follows that " +
			"minor, @latest tracks the newest. Without a config one is created holding only these tools. " +
			"Nothing else in the config is changed or applied. " + quickExitCodes,
		Example: "  dittybag install k9s stern\n  dittybag install talosctl@1.11 kubectl@1.34.2",
		Args:    cobra.MinimumNArgs(1),
		ValidArgsFunction: func(_ *cobra.Command, _ []string, toComplete string) ([]cobra.Completion, cobra.ShellCompDirective) {
			if name, ver, ok := strings.Cut(toComplete, "@"); ok {
				var out []string
				for _, v := range completeVersions(getenv, name, ver) {
					out = append(out, name+"@"+v)
				}
				return out, cobra.ShellCompDirectiveNoFileComp
			}
			return completeTools(loadCatalog(), toComplete), cobra.ShellCompDirectiveNoFileComp
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			d, err := loadDeps(ctx, getenv)
			if err != nil {
				fmt.Fprintln(cmd.ErrOrStderr(), "dittybag:", err)
				return exitError{exitFailed}
			}
			wire := func(cfg *config.Config) (*Deps, error) { return deps(ctx, d.Paths, cfg, getenv) }
			return codeErr(runInstall(ctx, d, args, takeOver, wire, cmd.OutOrStdout(), cmd.ErrOrStderr()))
		},
	}
	c.Flags().BoolVar(&takeOver, "take-over", false, "move an unmanaged file in the way aside (to <file>.pre-dittybag)")
	return c
}

// runInstall adds the tools of specs ("k9s", "talosctl@1.11") to the config
// and applies them. Without a config, wire builds the dependencies for a new
// one holding only these tools.
func runInstall(ctx context.Context, d *Deps, specs []string, takeOver bool, wire func(*config.Config) (*Deps, error),
	stdout, stderr io.Writer) int {
	created := false
	if d.CfgErr != nil {
		if !errors.Is(d.CfgErr, fs.ErrNotExist) {
			fmt.Fprintf(stderr, "dittybag: %s\n", configMessage(d))
			return exitConfig
		}
		nd, err := wire(&config.Config{Version: 1, CLIs: map[string]config.Policy{}})
		if err != nil {
			fmt.Fprintln(stderr, "dittybag:", err)
			return exitFailed
		}
		d, created = nd, true
	}
	cfg := cloneConfig(d.Cfg)
	var names []string
	for _, spec := range specs {
		name, arg, hasVer := strings.Cut(spec, "@")
		if _, msg := lookupTool(d, name); msg != "" {
			fmt.Fprintln(stderr, "dittybag:", msg)
			return exitConfig
		}
		switch {
		case hasVer:
			pol, err := parsePolicy(arg)
			if err != nil {
				fmt.Fprintf(stderr, "dittybag: %s: %v\n", name, err)
				return exitConfig
			}
			cfg.CLIs[name] = pol
		default:
			if _, ok := cfg.CLIs[name]; !ok {
				cfg.CLIs[name] = config.Policy{Kind: config.TrackLatest}
			}
		}
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	var onSaved func()
	if created {
		onSaved = func() { fmt.Fprintln(stdout, "created", d.Paths.ConfigFile()) }
	}
	return applyTools(ctx, d, cfg, names, takeOver, onSaved, stdout, stderr)
}

func newRemoveCmd(getenv func(string) string) *cobra.Command {
	var yes bool
	c := &cobra.Command{
		Use:   "remove <tool>...",
		Short: "Remove tools from the config, with every installed version and link",
		Long: "Remove each tool from the config and delete its installed versions and its links in the bin " +
			"dir. Prints what will go and asks first; without a terminal it needs --yes. Files dittybag does " +
			"not own are never touched. " + quickExitCodes,
		Args: cobra.MinimumNArgs(1),
		ValidArgsFunction: func(_ *cobra.Command, _ []string, toComplete string) ([]cobra.Completion, cobra.ShellCompDirective) {
			return completeTools(loadCatalog(), toComplete), cobra.ShellCompDirectiveNoFileComp
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			d, err := loadDeps(ctx, getenv)
			if err != nil {
				fmt.Fprintln(cmd.ErrOrStderr(), "dittybag:", err)
				return exitError{exitFailed}
			}
			return codeErr(runRemove(ctx, d, args, yes, stdinIsTTY(), cmd.InOrStdin(), cmd.OutOrStdout(), cmd.ErrOrStderr()))
		},
	}
	c.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask for confirmation")
	return c
}

// runRemove drops tools from the config and removes them through the same
// planner path as the TUI's removals.
func runRemove(ctx context.Context, d *Deps, names []string, yes, tty bool, in io.Reader, stdout, stderr io.Writer) int {
	if d.CfgErr != nil {
		fmt.Fprintf(stderr, "dittybag: %s\n", configMessage(d))
		return exitConfig
	}
	var tools []string
	for _, n := range names {
		if _, ok := d.Catalog.Get(n); !ok {
			_, msg := lookupTool(d, n)
			fmt.Fprintln(stderr, "dittybag:", msg)
			return exitConfig
		}
		if !slices.Contains(tools, n) {
			tools = append(tools, n)
		}
	}
	unlock, code := lockOrExit(d, stderr)
	if code != exitOK {
		return code
	}
	defer unlock()

	cfg := cloneConfig(d.Cfg)
	sub := onlyTools(cfg, nil)
	st := plan.Observe(ctx, sub, d.Catalog, d.Store, d.Source, nil, nil, nil, nil)
	var lines []string
	var configured []string
	for _, n := range tools {
		cs := st.CLIs[n]
		if cs.Err != nil {
			fmt.Fprintf(stderr, "dittybag: %s: %v\n", n, cs.Err)
			return exitFailed
		}
		_, inCfg := cfg.CLIs[n]
		if !inCfg && len(cs.Installed) == 0 {
			fmt.Fprintf(stderr, "dittybag: %s is not configured or installed\n", n)
			return exitFailed
		}
		if inCfg {
			configured = append(configured, n)
			lines = append(lines, n+": config entry")
			delete(cfg.CLIs, n)
		}
		for _, v := range cs.Installed {
			l := fmt.Sprintf("%s: version %s", n, v)
			if cs.Active != nil && *cs.Active == v {
				l += " (active)"
			}
			lines = append(lines, l)
		}
		for _, link := range ownedLinks(d, n, cs) {
			lines = append(lines, n+": link "+link)
		}
	}
	p := limitPlan(plan.Build(sub, st, plan.Apply, plan.Removals{CLIs: tools}), tools)
	for _, e := range p.Errors {
		fmt.Fprintln(stderr, "dittybag:", e)
	}
	if len(p.Errors) > 0 {
		return exitFailed
	}
	for _, l := range lines {
		fmt.Fprintln(stdout, l)
	}
	if !yes {
		if !tty {
			fmt.Fprintln(stderr, "dittybag: refusing to remove without confirmation on a non-interactive stdin; pass --yes")
			return exitFailed
		}
		prompt := fmt.Sprintf("Remove %s? [y/N] ", tools[0])
		if len(tools) > 1 {
			prompt = fmt.Sprintf("Remove %d tools? [y/N] ", len(tools))
		}
		if !confirm(in, stdout, prompt) {
			fmt.Fprintln(stdout, "nothing removed")
			return exitOK
		}
	}
	if len(configured) > 0 {
		if err := config.Save(d.Paths.ConfigFile(), cfg); err != nil {
			fmt.Fprintf(stderr, "dittybag: save config: %v\n", err)
			return exitFailed
		}
		for _, n := range configured {
			fmt.Fprintf(stdout, "removed %s from the config\n", n)
		}
	}
	res, _ := executePrinted(ctx, d.applyEnv(), p, stdout)
	for _, f := range res.Failed {
		fmt.Fprintf(stderr, "dittybag: %s: %v\n", describeFailed(f.Action), f.Err)
	}
	if len(res.Failed) > 0 {
		return exitFailed
	}
	return exitOK
}

// ownedLinks lists the links in the bin dir that dittybag owns for tool:
// the active links first, then the versioned ones, newest version first.
func ownedLinks(d *Deps, name string, cs plan.CLIState) []string {
	t, _ := d.Catalog.Get(name)
	var out []string
	for _, b := range t.Binaries {
		if p := filepath.Join(d.Paths.Bin, b); d.Store.Owned(p) {
			out = append(out, p)
		}
	}
	for _, v := range cs.Installed {
		for _, b := range t.Binaries {
			if p := filepath.Join(d.Paths.Bin, b+"-"+v.Dashed()); d.Store.Owned(p) {
				out = append(out, p)
			}
		}
	}
	return out
}
