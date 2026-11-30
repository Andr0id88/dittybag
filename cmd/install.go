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
		d = nd
	}
	pols := map[string]*config.Policy{} // nil: keep a configured policy
	var names []string
	for _, spec := range specs {
		name, arg, hasVer := strings.Cut(spec, "@")
		if _, msg := lookupTool(d, name); msg != "" {
			fmt.Fprintln(stderr, "dittybag:", msg)
			return exitConfig
		}
		if hasVer {
			pol, err := parsePolicy(arg)
			if err != nil {
				fmt.Fprintf(stderr, "dittybag: %s: %v\n", name, err)
				return exitConfig
			}
			pols[name] = &pol
		} else if _, seen := pols[name]; !seen {
			pols[name] = nil
		}
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	edit := func(cfg *config.Config) {
		for _, n := range names {
			switch _, ok := cfg.CLIs[n]; {
			case pols[n] != nil:
				cfg.CLIs[n] = *pols[n]
			case !ok:
				cfg.CLIs[n] = config.Policy{Kind: config.TrackLatest}
			}
		}
	}
	return applyTools(ctx, d, edit, names, takeOver, true, stdout, stderr)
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
// planner path as the TUI's removals. It shows what will go and asks before
// taking the lock; under the lock it reads the config again and goes ahead
// only when what would go is still what was shown.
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
	shown, code := previewRemove(ctx, d, d.Cfg, tools, stderr)
	if code != exitOK {
		return code
	}
	for _, l := range shown.lines {
		fmt.Fprintln(stdout, l)
	}
	for _, w := range removeWarnings(d, shown.cfg, tools) {
		fmt.Fprintln(stderr, "dittybag:", w)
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
	unlock, code := lockOrExit(d, stderr)
	if code != exitOK {
		return code
	}
	defer unlock()

	cfg, _, code := reloadConfig(d, false, stderr)
	if code != exitOK {
		return code
	}
	now, code := previewRemove(ctx, d, cfg, tools, stderr)
	if code != exitOK {
		return code
	}
	if !slices.Equal(now.lines, shown.lines) || !slices.Equal(now.plan.Actions, shown.plan.Actions) {
		fmt.Fprintln(stderr, "dittybag: what would be removed changed since it was shown; nothing removed. Now it is:")
		for _, l := range now.lines {
			fmt.Fprintln(stdout, l)
		}
		return exitFailed
	}
	if len(now.configured) > 0 {
		if err := config.Save(d.Paths.ConfigFile(), now.cfg); err != nil {
			fmt.Fprintf(stderr, "dittybag: save config: %v\n", err)
			return exitFailed
		}
		for _, n := range now.configured {
			fmt.Fprintf(stdout, "removed %s from the config\n", n)
		}
	}
	res, _ := executePrinted(ctx, d.applyEnv(), now.plan, stdout)
	for _, f := range res.Failed {
		fmt.Fprintf(stderr, "dittybag: %s: %v\n", describeFailed(f.Action), f.Err)
	}
	if len(res.Failed) > 0 {
		return exitFailed
	}
	return exitOK
}

// removePreview is what removing tools from a config would do.
type removePreview struct {
	cfg        *config.Config // the config without the tools
	lines      []string       // what goes, as shown
	configured []string       // the tools that are in the config
	plan       plan.Plan
}

// previewRemove works out what removing tools from cfg would do. cfg is not
// changed.
func previewRemove(ctx context.Context, d *Deps, cfg *config.Config, tools []string, stderr io.Writer) (removePreview, int) {
	r := removePreview{cfg: cloneConfig(cfg)}
	sub := onlyTools(r.cfg, nil)
	st := plan.Observe(ctx, sub, d.Catalog, d.Store, d.Source, nil, nil, nil, nil)
	for _, n := range tools {
		cs := st.CLIs[n]
		if cs.Err != nil {
			fmt.Fprintf(stderr, "dittybag: %s: %v\n", n, cs.Err)
			return r, exitFailed
		}
		_, inCfg := r.cfg.CLIs[n]
		if !inCfg && len(cs.Installed) == 0 {
			fmt.Fprintf(stderr, "dittybag: %s is not configured or installed\n", n)
			return r, exitFailed
		}
		if inCfg {
			r.configured = append(r.configured, n)
			r.lines = append(r.lines, n+": config entry")
			delete(r.cfg.CLIs, n)
		}
		for _, v := range cs.Installed {
			l := fmt.Sprintf("%s: version %s", n, v)
			if cs.Active != nil && *cs.Active == v {
				l += " (active)"
			}
			r.lines = append(r.lines, l)
		}
		for _, link := range ownedLinks(d, n, cs) {
			r.lines = append(r.lines, n+": link "+link)
		}
	}
	r.plan = limitPlan(plan.Build(sub, st, plan.Apply, plan.Removals{CLIs: tools}), tools)
	for _, e := range r.plan.Errors {
		fmt.Fprintln(stderr, "dittybag:", e)
	}
	if len(r.plan.Errors) > 0 {
		return r, exitFailed
	}
	return r, exitOK
}

// removeWarnings are the TUI's warnings for unticking kubectl or helm while
// krew plugins, or helm repos and plugins, still need it and no other copy
// is on PATH. cfg is the config after the removal.
func removeWarnings(d *Deps, cfg *config.Config, tools []string) []string {
	var out []string
	other := func(name string) bool {
		_, err := d.sysLookPath()(name)
		return err == nil
	}
	if slices.Contains(tools, "kubectl") && len(cfg.Krew.Plugins) > 0 && !other("kubectl") {
		out = append(out, "krew plugins need kubectl; they will fail on apply without it")
	}
	if slices.Contains(tools, "helm") && len(cfg.Helm.Repos)+len(cfg.Helm.Plugins) > 0 && !other("helm") {
		out = append(out, "helm repos and plugins need helm; they will fail on apply without it")
	}
	return out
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
