package plan

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/Andr0id88/kgear/internal/catalog"
	"github.com/Andr0id88/kgear/internal/config"
	"github.com/Andr0id88/kgear/internal/helm"
	"github.com/Andr0id88/kgear/internal/krew"
	"github.com/Andr0id88/kgear/internal/probe"
	"github.com/Andr0id88/kgear/internal/runner"
	"github.com/Andr0id88/kgear/internal/source"
	"github.com/Andr0id88/kgear/internal/store"
	"github.com/Andr0id88/kgear/internal/version"
)

// maxFetches bounds the concurrent release lookups in Observe.
const maxFetches = 4

// maxProbes bounds the concurrent version commands for system copies.
const maxProbes = 8

// SystemProbe finds the copies of catalog tools on PATH that kgear does
// not own. LookPath should skip owned links itself so that a system copy
// later on PATH is still found; Observe skips managed paths regardless. R must
// be the guarded runner in production.
type SystemProbe struct {
	R        runner.Runner
	LookPath func(string) (string, error)
}

// Observe reads the machine. Installed, active and conflict data is read for
// every catalog tool (so a tool just removed from the config can still be
// removed); available versions are fetched only for CLIs in cfg, up to
// maxFetches at a time. Failures are recorded per section, never swallowed.
// k and h are nil when their binaries are absent. lookPath reports whether
// kubectl/helm are on PATH. With sys set, every catalog tool's system copy
// is recorded in CLIState.System; not finding or not reading one is not an
// error.
func Observe(ctx context.Context, cfg *config.Config, cat *catalog.Catalog, s store.Store, src source.Source,
	k *krew.Krew, h *helm.Helm, lookPath func(string) (string, error), sys *SystemProbe) State {
	return ObserveWith(ctx, ObserveOptions{}, cfg, cat, s, src, k, h, lookPath, sys)
}

// ObserveOptions are opt-ins to Observe.
type ObserveOptions struct {
	// IncludePinned also looks up releases for pinned CLIs, so the TUI can
	// say what is newer. A failed lookup for a pin goes to
	// CLIState.AvailableErr, not Err. sync leaves it off: a rate limit
	// must never fail a pin that is already right.
	IncludePinned bool
}

// ObserveWith is Observe with options.
func ObserveWith(ctx context.Context, opts ObserveOptions, cfg *config.Config, cat *catalog.Catalog, s store.Store, src source.Source,
	k *krew.Krew, h *helm.Helm, lookPath func(string) (string, error), sys *SystemProbe) State {
	st := State{CLIs: map[string]CLIState{}}
	tools := cat.Tools()
	states := make([]CLIState, len(tools))
	sem := make(chan struct{}, maxFetches)
	probes := make(chan struct{}, maxProbes)
	var wg sync.WaitGroup
	for i, t := range tools {
		cs := &states[i]
		if sys != nil && len(t.Binaries) > 0 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				probes <- struct{}{}
				defer func() { <-probes }()
				cs.System = systemCopy(ctx, s, sys, t)
			}()
		}
		if inst, err := s.Installed(t.Name); err != nil {
			cs.Err = err
		} else {
			cs.Installed = inst
		}
		if act, err := s.Active(t); err != nil {
			cs.Err = errors.Join(cs.Err, err)
		} else {
			cs.Active = act
		}
		cs.Conflicts = s.Conflicts(t)
		cs.VersionedConflicts = s.VersionedConflicts(t)
		if pol, ok := cfg.CLIs[t.Name]; ok && cs.Err == nil && (pol.Kind != config.Pin || opts.IncludePinned) {
			pin := pol.Kind == config.Pin
			wg.Add(1)
			sem <- struct{}{}
			go func() {
				defer func() { <-sem; wg.Done() }()
				var av []version.V
				var dates map[version.V]time.Time
				var err error
				if ds, ok := src.(source.Dated); ok {
					av, dates, err = ds.VersionsDated(ctx, t)
				} else {
					av, err = src.Versions(ctx, t)
				}
				switch {
				case err != nil && pin:
					cs.AvailableErr = err
				case err != nil:
					cs.Err = err
				default:
					cs.Available, cs.Released = av, dates
				}
			}()
		}
	}
	wg.Wait()
	for i, t := range tools {
		cs := states[i]
		if _, wanted := cfg.CLIs[t.Name]; wanted || cs.Err != nil || len(cs.Installed) > 0 || cs.System != nil {
			st.CLIs[t.Name] = cs
		}
	}
	for name := range cfg.CLIs {
		if _, ok := cat.Get(name); !ok {
			st.CLIs[name] = CLIState{Err: errors.New("unknown tool")}
		}
	}

	have := func(name string) bool {
		if _, ok := cfg.CLIs[name]; ok {
			return true
		}
		if lookPath == nil {
			return false
		}
		_, err := lookPath(name)
		return err == nil
	}
	st.HaveKubectl, st.HaveHelm = have("kubectl"), have("helm")

	if k != nil && k.Present() {
		st.KrewPresent = true
		if plugins, err := k.List(ctx); err != nil {
			st.KrewErr = err
		} else {
			st.KrewPlugins = plugins
		}
	}
	if h != nil {
		repos, err := h.Repos(ctx)
		if err != nil {
			st.HelmErr = err
			return st
		}
		plugins, err := h.Plugins(ctx)
		if err != nil {
			st.HelmErr = err
			return st
		}
		st.HelmRepos, st.HelmPlugins = repos, plugins
	}
	return st
}

// systemCopy is t's first binary as found by sys.LookPath, unless it is
// kgear's (store.Managed), with its version when the version command reports one.
func systemCopy(ctx context.Context, s store.Store, sys *SystemProbe, t catalog.Tool) *SystemCopy {
	p, err := sys.LookPath(t.Binaries[0])
	if err != nil || s.Managed(p) {
		return nil
	}
	sc := &SystemCopy{Path: p}
	if v, ok := probe.Version(ctx, sys.R, p, t.VersionArgs); ok {
		sc.Version = &v
	}
	return sc
}
