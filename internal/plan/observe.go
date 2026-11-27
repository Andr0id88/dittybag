package plan

import (
	"context"
	"errors"

	"github.com/Andr0id88/dittybag/internal/catalog"
	"github.com/Andr0id88/dittybag/internal/config"
	"github.com/Andr0id88/dittybag/internal/helm"
	"github.com/Andr0id88/dittybag/internal/krew"
	"github.com/Andr0id88/dittybag/internal/source"
	"github.com/Andr0id88/dittybag/internal/store"
)

// Observe reads the machine. Installed, active and conflict data is read for
// every catalog tool (so a tool just removed from the config can still be
// removed); available versions are fetched only for CLIs in cfg. Failures are
// recorded per section, never swallowed. k and h are nil when their binaries
// are absent. lookPath reports whether kubectl/helm are on PATH.
func Observe(ctx context.Context, cfg *config.Config, cat *catalog.Catalog, s store.Store, src source.Source,
	k *krew.Krew, h *helm.Helm, lookPath func(string) (string, error)) State {
	st := State{CLIs: map[string]CLIState{}}
	for _, t := range cat.Tools() {
		_, wanted := cfg.CLIs[t.Name]
		var cs CLIState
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
		if pol, ok := cfg.CLIs[t.Name]; ok && cs.Err == nil && pol.Kind != config.Pin {
			av, err := src.Versions(ctx, t)
			if err != nil {
				cs.Err = err
			}
			cs.Available = av
		}
		if wanted || cs.Err != nil || len(cs.Installed) > 0 {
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
