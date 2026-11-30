package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/Andr0id88/dittybag/internal/apply"
	"github.com/Andr0id88/dittybag/internal/catalog"
	"github.com/Andr0id88/dittybag/internal/config"
	"github.com/Andr0id88/dittybag/internal/plan"
	"github.com/Andr0id88/dittybag/internal/version"
)

const quickExitCodes = "Exit codes: 0 ok, 1 a lookup or change failed, 2 a bad tool or version, or the config missing or invalid, " +
	"3 another dittybag is running."

func newUseCmd(getenv func(string) string) *cobra.Command {
	var takeOver bool
	c := &cobra.Command{
		Use:   "use <tool> <version>",
		Short: "Switch a tool to a version and keep it there",
		Long: "Set a tool's version policy and apply it at once. <version> is MAJOR.MINOR.PATCH (pin that " +
			"version), MAJOR.MINOR (follow patch releases of that minor) or latest. A tool that is not in the " +
			"config yet is added. Nothing else in the config is changed or applied. " + quickExitCodes,
		Example: "  dittybag use talosctl 1.11\n  dittybag use kubectl 1.34.2\n  dittybag use k9s latest",
		Args:    cobra.ExactArgs(2),
		ValidArgsFunction: func(_ *cobra.Command, args []string, toComplete string) ([]cobra.Completion, cobra.ShellCompDirective) {
			switch len(args) {
			case 0:
				return completeTools(loadCatalog(), toComplete), cobra.ShellCompDirectiveNoFileComp
			case 1:
				return completeVersions(getenv, args[0], toComplete), cobra.ShellCompDirectiveNoFileComp
			}
			return nil, cobra.ShellCompDirectiveNoFileComp
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			d, err := loadDeps(ctx, getenv)
			if err != nil {
				fmt.Fprintln(cmd.ErrOrStderr(), "dittybag:", err)
				return exitError{exitFailed}
			}
			return codeErr(runUse(ctx, d, args[0], args[1], takeOver, cmd.OutOrStdout(), cmd.ErrOrStderr()))
		},
	}
	c.Flags().BoolVar(&takeOver, "take-over", false, "move an unmanaged file in the way aside (to <file>.pre-dittybag)")
	return c
}

// codeErr turns an exit code into what RunE returns.
func codeErr(code int) error {
	if code != exitOK {
		return exitError{code}
	}
	return nil
}

// runUse sets one tool's policy from a version argument and applies it.
func runUse(ctx context.Context, d *Deps, name, arg string, takeOver bool, stdout, stderr io.Writer) int {
	if d.CfgErr != nil {
		fmt.Fprintf(stderr, "dittybag: %s\n", configMessage(d))
		return exitConfig
	}
	if _, msg := lookupTool(d, name); msg != "" {
		fmt.Fprintln(stderr, "dittybag:", msg)
		return exitConfig
	}
	pol, err := parsePolicy(arg)
	if err != nil {
		fmt.Fprintf(stderr, "dittybag: %s: %v\n", name, err)
		return exitConfig
	}
	cfg := cloneConfig(d.Cfg)
	cfg.CLIs[name] = pol
	return applyTools(ctx, d, cfg, []string{name}, takeOver, nil, stdout, stderr)
}

// parsePolicy reads a version argument: MAJOR.MINOR.PATCH pins, MAJOR.MINOR
// tracks that minor, latest tracks the newest release.
func parsePolicy(arg string) (config.Policy, error) {
	bad := fmt.Errorf("bad version %q, want MAJOR.MINOR.PATCH, MAJOR.MINOR or latest", arg)
	if arg == "latest" {
		return config.Policy{Kind: config.TrackLatest}, nil
	}
	s := strings.TrimPrefix(arg, "v")
	switch strings.Count(s, ".") {
	case 1:
		maj, min, _ := strings.Cut(s, ".")
		a, errA := strconv.Atoi(maj)
		b, errB := strconv.Atoi(min)
		if errA != nil || errB != nil || a < 0 || b < 0 || maj[0] == '+' || min[0] == '+' {
			return config.Policy{}, bad
		}
		return config.Policy{Kind: config.TrackMinor, Major: a, Minor: b}, nil
	case 2:
		v, err := version.Parse(s)
		if err != nil || v.String() != s {
			return config.Policy{}, bad
		}
		return config.Policy{Kind: config.Pin, Pin: v}, nil
	}
	return config.Policy{}, bad
}

// policyText is how a policy is shown: "latest", "1.11.x" or "pin 1.11.3".
func policyText(p config.Policy) string {
	switch p.Kind {
	case config.Pin:
		return "pin " + p.Pin.String()
	case config.TrackMinor:
		return fmt.Sprintf("%d.%d.x", p.Major, p.Minor)
	}
	return "latest"
}

// lookupTool finds name in the catalog. msg explains a miss (with close
// names) or a tool without a build for this machine.
func lookupTool(d *Deps, name string) (catalog.Tool, string) {
	t, ok := d.Catalog.Get(name)
	if !ok {
		msg := fmt.Sprintf("unknown tool %q", name)
		if close := closeNames(d.Catalog, name); len(close) > 0 {
			msg += "; did you mean " + orList(close) + "?"
		} else {
			msg += "; dittybag list --all shows every tool"
		}
		return t, msg
	}
	if !t.Supports(d.Target) {
		return t, fmt.Sprintf("%s has no build for %s/%s", name, d.Target.OS, d.Target.Arch)
	}
	return t, ""
}

// closeNames lists up to three catalog names that share a prefix with name
// or are a few edits away (one for names of up to four letters, else two),
// closest first.
func closeNames(cat *catalog.Catalog, name string) []string {
	type cand struct {
		name string
		dist int
	}
	maxEdits := 2
	if len(name) <= 4 {
		maxEdits = 1
	}
	var cs []cand
	for _, t := range cat.Tools() {
		d := editDistance(name, t.Name)
		prefix := len(name) >= 2 && (strings.HasPrefix(t.Name, name) || strings.HasPrefix(name, t.Name))
		if d <= maxEdits || prefix {
			cs = append(cs, cand{t.Name, d})
		}
	}
	slices.SortStableFunc(cs, func(a, b cand) int { return a.dist - b.dist })
	var out []string
	for i := 0; i < len(cs) && i < 3; i++ {
		out = append(out, cs[i].name)
	}
	return out
}

// editDistance is the Levenshtein distance of a and b.
func editDistance(a, b string) int {
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur := make([]int, len(b)+1)
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(b)]
}

// orList joins names as "a", "a or b", "a, b or c".
func orList(names []string) string {
	if len(names) == 1 {
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " or " + names[len(names)-1]
}

// cloneConfig copies cfg deeply enough to change its CLIs.
func cloneConfig(cfg *config.Config) *config.Config {
	c := *cfg
	c.CLIs = make(map[string]config.Policy, len(cfg.CLIs))
	for k, v := range cfg.CLIs {
		c.CLIs[k] = v
	}
	return &c
}

// onlyTools is cfg reduced to the named CLIs, without krew or helm, so that
// observing and planning it touches nothing else.
func onlyTools(cfg *config.Config, names []string) *config.Config {
	c := &config.Config{Version: cfg.Version, BinDir: cfg.BinDir, CLIs: map[string]config.Policy{}}
	for _, n := range names {
		if p, ok := cfg.CLIs[n]; ok {
			c.CLIs[n] = p
		}
	}
	return c
}

// limitPlan keeps the CLI actions of the named tools: the plan of a reduced
// config has nothing else, and this makes sure of it.
func limitPlan(p plan.Plan, names []string) plan.Plan {
	out := plan.Plan{Notices: p.Notices, Errors: p.Errors}
	for _, a := range p.Actions {
		switch a.Kind {
		case plan.InstallCLI, plan.SwitchCLI, plan.RemoveCLI, plan.DeactivateCLI, plan.MoveAside:
			if slices.Contains(names, a.Name) {
				out.Actions = append(out.Actions, a)
			}
		}
	}
	return out
}

// lockOrExit takes the lock that sync and the TUI's apply take. code is
// non-zero when it is not held.
func lockOrExit(d *Deps, stderr io.Writer) (unlock func(), code int) {
	unlock, err := apply.Lock(d.Paths)
	if errors.Is(err, apply.ErrLocked) {
		fmt.Fprintln(stderr, "dittybag: another dittybag is running")
		return nil, exitLocked
	}
	if err != nil {
		fmt.Fprintf(stderr, "dittybag: lock: %v\n", err)
		return nil, exitFailed
	}
	return unlock, exitOK
}

// applyTools validates cfg's policies for names against the releases, saves
// cfg and applies the change to those tools only, the way the TUI applies a
// selection (plan.Apply), printing sync's lines. cfg is saved only when
// every check passed; a failed apply leaves it saved. onSaved runs right
// after the save.
func applyTools(ctx context.Context, d *Deps, cfg *config.Config, names []string, takeOver bool,
	onSaved func(), stdout, stderr io.Writer) int {
	if err := cfg.Validate(func(n string) bool { _, ok := d.Catalog.Get(n); return ok }); err != nil {
		fmt.Fprintln(stderr, "dittybag:", err)
		return exitConfig
	}
	unlock, code := lockOrExit(d, stderr)
	if code != exitOK {
		return code
	}
	defer unlock()

	sub := onlyTools(cfg, names)
	st := plan.Observe(ctx, sub, d.Catalog, d.Store, d.Source, nil, nil, nil, nil)
	targets := map[string]version.V{}
	for _, n := range names {
		target, code := checkRelease(ctx, d, n, sub.CLIs[n], st.CLIs[n], stderr)
		if code != exitOK {
			return code
		}
		targets[n] = target
	}
	p := limitPlan(plan.Build(sub, st, plan.Apply, plan.Removals{}), names)
	for _, e := range p.Errors {
		fmt.Fprintln(stderr, "dittybag:", e)
	}
	if len(p.Errors) > 0 {
		return exitFailed
	}
	if !takeOver {
		blocked := false
		for _, a := range p.Actions {
			if a.Kind == plan.MoveAside {
				blocked = true
				fmt.Fprintf(stderr, "dittybag: %s: %s is not managed by dittybag; run dittybag to take it over, "+
					"pass --take-over to move it aside, or see dittybag takeover for removing the old copy\n", a.Name, a.From)
			}
		}
		if blocked {
			return exitFailed
		}
	}
	if err := config.Save(d.Paths.ConfigFile(), cfg); err != nil {
		fmt.Fprintf(stderr, "dittybag: save config: %v\n", err)
		return exitFailed
	}
	if onSaved != nil {
		onSaved()
	}
	res, _ := executePrinted(ctx, d.applyEnv(), p, stdout)
	acted := map[string]bool{}
	for _, a := range p.Actions {
		acted[a.Name] = true
	}
	for _, n := range names {
		if !acted[n] {
			fmt.Fprintf(stdout, "%s %s is already active\n", n, targets[n])
		}
	}
	for _, n := range p.Notices {
		fmt.Fprintln(stdout, n)
	}
	for _, f := range res.Failed {
		fmt.Fprintf(stderr, "dittybag: %s: %v\n", describeFailed(f.Action), f.Err)
	}
	if len(res.Failed) > 0 {
		return exitFailed
	}
	return exitOK
}

// checkRelease resolves pol for one tool. A failed lookup is exit 1; a
// version that has no release is a bad argument, exit 2.
func checkRelease(ctx context.Context, d *Deps, name string, pol config.Policy, cs plan.CLIState, stderr io.Writer) (version.V, int) {
	if cs.Err != nil {
		fmt.Fprintf(stderr, "dittybag: %s: %v\n", name, cs.Err)
		return version.V{}, exitFailed
	}
	if pol.Kind == config.Pin {
		if slices.Contains(cs.Installed, pol.Pin) {
			return pol.Pin, exitOK
		}
		t, _ := d.Catalog.Get(name)
		av, err := d.Source.Versions(ctx, t)
		if err != nil {
			fmt.Fprintf(stderr, "dittybag: %s: %v\n", name, err)
			return version.V{}, exitFailed
		}
		if !slices.Contains(av, pol.Pin) {
			fmt.Fprintf(stderr, "dittybag: %s has no release %s\n", name, pol.Pin)
			return version.V{}, exitConfig
		}
		return pol.Pin, exitOK
	}
	target, _, ok := pol.Resolve(cs.Available, cs.Current())
	if !ok {
		fmt.Fprintf(stderr, "dittybag: %s has no release matching %s\n", name, policyText(pol))
		return version.V{}, exitConfig
	}
	return target, exitOK
}
