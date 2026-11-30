// Package plan decides what to change on the machine. Build is the single
// brain shared by the TUI's apply and `kgear sync`; it is pure. Observe
// gathers the State it works from.
package plan

import (
	"fmt"
	"slices"
	"sort"
	"time"

	"github.com/Andr0id88/kgear/internal/config"
	"github.com/Andr0id88/kgear/internal/version"
)

// CLIState is what is known about one CLI tool.
type CLIState struct {
	Installed []version.V
	Active    *version.V
	Available []version.V
	// Released is when each available version was published, where the
	// source knows it. The plan never reads it; the TUI shows ages.
	Released  map[version.V]time.Time
	Conflicts []string
	// VersionedConflicts are unowned versioned names (talosctl-1-11-3) in the
	// bin dir, keyed by dashed version; they block installing that version.
	VersionedConflicts map[string][]string
	// System is the copy found on PATH outside kgear's links, if any.
	System *SystemCopy
	Err    error
	// AvailableErr is why a pinned tool's releases could not be looked up
	// (ObserveOptions.IncludePinned). A pin needs no release list, so it is
	// not an error: the plan ignores it.
	AvailableErr error
	// HeldBack is set by HoldYoung when every matching release is younger
	// than minAge: sync installs nothing for the tool, and says why.
	HeldBack bool
}

// SystemCopy is a tool binary on PATH that kgear does not own.
type SystemCopy struct {
	Path    string
	Version *version.V // nil when the version command gave no version
}

// Current is the version a policy resolves against: the active managed
// version, else the system copy's, so track latest stays in its major.
func (cs CLIState) Current() *version.V {
	if cs.Active != nil {
		return cs.Active
	}
	if cs.System != nil {
		return cs.System.Version
	}
	return nil
}

// State is the observed machine. A section with an Err carries no data.
type State struct {
	CLIs        map[string]CLIState
	HaveKubectl bool // kubectl is in cfg.CLIs or on PATH
	HaveHelm    bool // helm is in cfg.CLIs or on PATH
	KrewPresent bool
	KrewPlugins map[string]string
	KrewErr     error
	HelmRepos   map[string]string
	HelmPlugins map[string]string
	HelmErr     error
}

// Kind identifies an action.
type Kind string

// Action kinds.
const (
	InstallCLI          Kind = "InstallCLI"
	SwitchCLI           Kind = "SwitchCLI"
	RemoveCLI           Kind = "RemoveCLI"
	DeactivateCLI       Kind = "DeactivateCLI"
	MoveAside           Kind = "MoveAside"
	BootstrapKrew       Kind = "BootstrapKrew"
	KrewUpdateIndex     Kind = "KrewUpdateIndex"
	KrewInstall         Kind = "KrewInstall"
	KrewUpgradeAll      Kind = "KrewUpgradeAll"
	KrewUninstall       Kind = "KrewUninstall"
	HelmRepoAdd         Kind = "HelmRepoAdd"
	HelmRepoRemove      Kind = "HelmRepoRemove"
	HelmRepoUpdate      Kind = "HelmRepoUpdate"
	HelmPluginInstall   Kind = "HelmPluginInstall"
	HelmPluginUpdate    Kind = "HelmPluginUpdate"
	HelmPluginUninstall Kind = "HelmPluginUninstall"
)

// Action is one step. Name is the tool, plugin or repo. For CLIs From and To
// are versions (MoveAside: paths). Detail carries a URL for helm adds and installs.
type Action struct {
	Kind                   Kind
	Name, From, To, Detail string
}

// String is the line `kgear sync` prints for the action.
func (a Action) String() string {
	switch a.Kind {
	case InstallCLI:
		return fmt.Sprintf("installed %s %s", a.Name, a.To)
	case SwitchCLI:
		if a.From == "" {
			return fmt.Sprintf("activated %s %s", a.Name, a.To)
		}
		return fmt.Sprintf("switched %s %s -> %s", a.Name, a.From, a.To)
	case RemoveCLI:
		return fmt.Sprintf("removed %s %s", a.Name, a.To)
	case DeactivateCLI:
		return "deactivated " + a.Name
	case MoveAside:
		return fmt.Sprintf("moved aside %s -> %s", a.From, a.To)
	case BootstrapKrew:
		return "installed krew"
	case KrewUpdateIndex:
		return "updated krew index"
	case KrewInstall:
		return "installed krew plugin " + a.Name
	case KrewUpgradeAll:
		if a.Name != "" { // one changed plugin, from the executor's before/after diff
			return fmt.Sprintf("upgraded krew plugin %s %s -> %s", a.Name, a.From, a.To)
		}
		return "upgraded krew plugins"
	case KrewUninstall:
		return "uninstalled krew plugin " + a.Name
	case HelmRepoAdd:
		return "added helm repo " + a.Name
	case HelmRepoRemove:
		return "removed helm repo " + a.Name
	case HelmRepoUpdate:
		return "updated helm repos"
	case HelmPluginInstall:
		return "installed helm plugin " + a.Name
	case HelmPluginUpdate:
		return "updated helm plugin " + a.Name
	case HelmPluginUninstall:
		return "uninstalled helm plugin " + a.Name
	}
	return string(a.Kind) + " " + a.Name
}

// Mode selects who is asking.
type Mode int

const (
	// Sync is the unattended cron run: refreshes, never removes.
	Sync Mode = iota
	// Apply is the TUI: removals and move-asides, no routine refreshes.
	Apply
)

// Removals lists items the user unticked in the TUI session.
type Removals struct {
	CLIs, KrewPlugins, HelmRepos, HelmPlugins []string
}

func (r Removals) any() bool {
	return len(r.CLIs)+len(r.KrewPlugins)+len(r.HelmRepos)+len(r.HelmPlugins) > 0
}

// Plan is the ordered result of Build.
type Plan struct {
	Actions []Action
	Notices []string
	Errors  []error
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func describe(p config.Policy) string {
	switch p.Kind {
	case config.Pin:
		return p.Pin.String()
	case config.TrackMinor:
		return fmt.Sprintf("%d.%d.x", p.Major, p.Minor)
	}
	return "latest"
}

// Build turns the observed state and the config into ordered actions.
func Build(cfg *config.Config, st State, mode Mode, rm Removals) Plan {
	var p Plan
	if mode == Sync && rm.any() {
		p.Errors = append(p.Errors, fmt.Errorf("sync never removes"))
	}
	if mode == Sync {
		rm = Removals{}
	}
	// A newly selected dependency may not be in the last observation yet.
	if _, ok := cfg.CLIs["kubectl"]; ok {
		st.HaveKubectl = true
	}
	if _, ok := cfg.CLIs["helm"]; ok {
		st.HaveHelm = true
	}
	buildCLIs(&p, cfg, st, mode, rm)
	buildKrew(&p, cfg, st, mode, rm)
	buildHelm(&p, cfg, st, mode, rm)
	if mode == Apply {
		for _, name := range slices.Sorted(slices.Values(rm.CLIs)) {
			cs := st.CLIs[name]
			if cs.Err != nil {
				p.Errors = append(p.Errors, fmt.Errorf("%s: %w", name, cs.Err))
				continue
			}
			// Non-active versions first, then unlink, then the formerly active one.
			var active *version.V
			for _, v := range cs.Installed {
				if cs.Active != nil && *cs.Active == v {
					active = &v
					continue
				}
				p.Actions = append(p.Actions, Action{Kind: RemoveCLI, Name: name, To: v.String()})
			}
			if cs.Active != nil {
				p.Actions = append(p.Actions, Action{Kind: DeactivateCLI, Name: name})
			}
			if active != nil {
				p.Actions = append(p.Actions, Action{Kind: RemoveCLI, Name: name, To: active.String()})
			}
		}
	}
	return p
}

func buildCLIs(p *Plan, cfg *config.Config, st State, mode Mode, rm Removals) {
	names := sortedKeys(cfg.CLIs)
	// kubectl and helm first: krew and helm repos depend on them.
	rank := func(n string) int {
		if n == "kubectl" || n == "helm" {
			return 0
		}
		return 1
	}
	sort.SliceStable(names, func(i, j int) bool { return rank(names[i]) < rank(names[j]) })
	for _, name := range names {
		if slices.Contains(rm.CLIs, name) {
			continue
		}
		cs := st.CLIs[name]
		if cs.Err != nil {
			p.Errors = append(p.Errors, fmt.Errorf("%s: %w", name, cs.Err))
			continue
		}
		pol := cfg.CLIs[name]
		target, newer, ok := pol.Resolve(cs.Available, cs.Current())
		if !ok && cs.HeldBack {
			continue // a notice says what waits
		}
		if !ok {
			p.Errors = append(p.Errors, fmt.Errorf("%s: no release matches %s", name, describe(pol)))
			continue
		}
		if newer != nil {
			p.Notices = append(p.Notices, fmt.Sprintf("%s %s available (major update, pick it in the TUI)", name, newer))
		}
		if cs.Active != nil && *cs.Active == target {
			continue
		}
		blocking := cs.Conflicts
		if !slices.Contains(cs.Installed, target) {
			blocking = append(slices.Clone(blocking), cs.VersionedConflicts[target.Dashed()]...)
		}
		if len(blocking) > 0 {
			if mode == Sync {
				p.Errors = append(p.Errors, fmt.Errorf("%s: %s is not managed by kgear; open kgear to take it over", name, blocking[0]))
				continue
			}
			for _, c := range blocking {
				p.Actions = append(p.Actions, Action{Kind: MoveAside, Name: name, From: c, To: c + ".pre-kgear"})
			}
		}
		if !slices.Contains(cs.Installed, target) {
			p.Actions = append(p.Actions, Action{Kind: InstallCLI, Name: name, To: target.String()})
		}
		from := ""
		if cs.Active != nil {
			from = cs.Active.String()
		}
		p.Actions = append(p.Actions, Action{Kind: SwitchCLI, Name: name, From: from, To: target.String()})
	}
}

func buildKrew(p *Plan, cfg *config.Config, st State, mode Mode, rm Removals) {
	wanted := slices.Sorted(slices.Values(cfg.Krew.Plugins))
	wanted = slices.Compact(wanted)
	removing := mode == Apply && len(rm.KrewPlugins) > 0
	needed := cfg.Krew.Enabled || len(wanted) > 0
	if !needed && !removing {
		return
	}
	if needed && !st.HaveKubectl {
		p.Errors = append(p.Errors, fmt.Errorf("krew needs kubectl"))
		return
	}
	if st.KrewErr != nil {
		p.Errors = append(p.Errors, fmt.Errorf("krew: %w", st.KrewErr))
		return
	}
	if !st.KrewPresent {
		if !needed {
			return
		}
		p.Actions = append(p.Actions, Action{Kind: BootstrapKrew})
	} else if mode == Sync && len(wanted) > 0 {
		p.Actions = append(p.Actions, Action{Kind: KrewUpdateIndex})
	}
	for _, n := range wanted {
		if _, have := st.KrewPlugins[n]; !have || !st.KrewPresent {
			p.Actions = append(p.Actions, Action{Kind: KrewInstall, Name: n})
		}
	}
	if mode == Sync && st.KrewPresent && len(wanted) > 0 {
		p.Actions = append(p.Actions, Action{Kind: KrewUpgradeAll})
	}
	if mode == Apply {
		for _, n := range slices.Sorted(slices.Values(rm.KrewPlugins)) {
			if _, have := st.KrewPlugins[n]; have {
				p.Actions = append(p.Actions, Action{Kind: KrewUninstall, Name: n})
			}
		}
	}
}

func buildHelm(p *Plan, cfg *config.Config, st State, mode Mode, rm Removals) {
	h := cfg.Helm
	removing := mode == Apply && len(rm.HelmRepos)+len(rm.HelmPlugins) > 0
	if len(h.Repos) == 0 && len(h.Plugins) == 0 && !removing {
		return
	}
	if !st.HaveHelm {
		p.Errors = append(p.Errors, fmt.Errorf("helm repos need helm; add helm in the CLIs tab"))
		return
	}
	if st.HelmErr != nil {
		p.Errors = append(p.Errors, fmt.Errorf("helm: %w", st.HelmErr))
		return
	}
	for _, n := range sortedKeys(h.Repos) {
		if cur, have := st.HelmRepos[n]; !have || cur != h.Repos[n] {
			p.Actions = append(p.Actions, Action{Kind: HelmRepoAdd, Name: n, Detail: h.Repos[n]})
		}
	}
	if mode == Sync && len(h.Repos) > 0 {
		p.Actions = append(p.Actions, Action{Kind: HelmRepoUpdate})
	}
	for _, n := range sortedKeys(h.Plugins) {
		if _, have := st.HelmPlugins[n]; have {
			if mode == Sync {
				p.Actions = append(p.Actions, Action{Kind: HelmPluginUpdate, Name: n})
			}
		} else if h.Plugins[n] != "" {
			p.Actions = append(p.Actions, Action{Kind: HelmPluginInstall, Name: n, Detail: h.Plugins[n]})
		} else if !slices.Contains(rm.HelmPlugins, n) {
			// Adopted without a URL and since uninstalled: nothing to install from.
			p.Notices = append(p.Notices, fmt.Sprintf("helm plugin %s has no source URL; reinstall it once with its URL to manage it", n))
		}
	}
	if mode == Apply {
		for _, n := range slices.Sorted(slices.Values(rm.HelmRepos)) {
			if _, have := st.HelmRepos[n]; have {
				p.Actions = append(p.Actions, Action{Kind: HelmRepoRemove, Name: n})
			}
		}
		for _, n := range slices.Sorted(slices.Values(rm.HelmPlugins)) {
			if _, have := st.HelmPlugins[n]; have {
				p.Actions = append(p.Actions, Action{Kind: HelmPluginUninstall, Name: n})
			}
		}
	}
}
