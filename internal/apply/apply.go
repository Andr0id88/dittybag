// Package apply executes a plan, serialises runs with a lock and records the
// outcome of the last sync.
package apply

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"syscall"
	"time"

	"github.com/Andr0id88/dittybag/internal/catalog"
	"github.com/Andr0id88/dittybag/internal/helm"
	"github.com/Andr0id88/dittybag/internal/krew"
	"github.com/Andr0id88/dittybag/internal/paths"
	"github.com/Andr0id88/dittybag/internal/plan"
	"github.com/Andr0id88/dittybag/internal/source"
	"github.com/Andr0id88/dittybag/internal/store"
	"github.com/Andr0id88/dittybag/internal/version"
)

// Env is everything Execute needs. Krew and Helm are nil when unusable;
// actions that need them then fail instead of being skipped silently.
type Env struct {
	Store     store.Store
	Source    source.Source
	Catalog   *catalog.Catalog
	Krew      *krew.Krew
	Helm      *helm.Helm
	Bootstrap func(ctx context.Context) error
	Target    catalog.Target
}

// Failure is an action that did not complete.
type Failure struct {
	Action plan.Action
	Err    error
}

// Result lists what happened. Done holds only visible changes: routine
// refreshes that change nothing (krew index, helm repo and plugin updates)
// are not recorded.
type Result struct {
	Done   []plan.Action
	Failed []Failure
}

var errSkipped = errors.New("skipped: install failed")

// Execute runs the actions in order and keeps going after a failure, except
// that a failed InstallCLI skips that CLI's SwitchCLI and a failed
// BootstrapKrew skips every krew action. progress, if set, is called once per
// failed action and per visible change.
func Execute(ctx context.Context, env Env, p plan.Plan, progress func(a plan.Action, err error)) Result {
	var res Result
	failedInstall := map[string]bool{}
	krewDead := false
	report := func(a plan.Action, err error) {
		if err != nil {
			res.Failed = append(res.Failed, Failure{a, err})
		} else {
			res.Done = append(res.Done, a)
		}
		if progress != nil {
			progress(a, err)
		}
	}
	for _, a := range p.Actions {
		if err := ctx.Err(); err != nil {
			report(a, fmt.Errorf("interrupted: %w", err))
			break
		}
		switch {
		case a.Kind == plan.SwitchCLI && failedInstall[a.Name]:
			report(a, errSkipped)
			continue
		case isKrew(a.Kind) && krewDead:
			report(a, errors.New("skipped: krew bootstrap failed"))
			continue
		}
		changes, err := run(ctx, env, a)
		if err != nil {
			switch a.Kind {
			case plan.InstallCLI:
				failedInstall[a.Name] = true
			case plan.BootstrapKrew:
				krewDead = true
			}
			report(a, err)
			continue
		}
		for _, c := range changes {
			report(c, nil)
		}
	}
	return res
}

func isKrew(k plan.Kind) bool {
	switch k {
	case plan.KrewUpdateIndex, plan.KrewInstall, plan.KrewUpgradeAll, plan.KrewUninstall:
		return true
	}
	return false
}

// run performs one action and returns the visible changes it made.
func run(ctx context.Context, env Env, a plan.Action) ([]plan.Action, error) {
	one := []plan.Action{a}
	switch a.Kind {
	case plan.InstallCLI, plan.SwitchCLI, plan.RemoveCLI, plan.DeactivateCLI:
		return one, runCLI(ctx, env, a)
	case plan.MoveAside:
		_, err := env.Store.MoveAside(a.From)
		return one, err
	case plan.BootstrapKrew:
		if env.Bootstrap == nil {
			return nil, errors.New("krew bootstrap is not available")
		}
		return one, env.Bootstrap(ctx)
	case plan.KrewUpdateIndex, plan.KrewInstall, plan.KrewUninstall, plan.KrewUpgradeAll:
		if env.Krew == nil {
			return nil, errors.New("krew is not available (needs kubectl)")
		}
		return runKrew(ctx, env.Krew, a)
	case plan.HelmRepoAdd, plan.HelmRepoRemove, plan.HelmRepoUpdate,
		plan.HelmPluginInstall, plan.HelmPluginUpdate, plan.HelmPluginUninstall:
		if env.Helm == nil {
			return nil, errors.New("helm is not available")
		}
		return runHelm(ctx, env.Helm, a)
	}
	return nil, fmt.Errorf("unknown action kind %q", a.Kind)
}

func runCLI(ctx context.Context, env Env, a plan.Action) error {
	t, ok := env.Catalog.Get(a.Name)
	if !ok {
		return fmt.Errorf("unknown tool %q", a.Name)
	}
	if a.Kind == plan.DeactivateCLI {
		return env.Store.Deactivate(t)
	}
	v, err := version.Parse(a.To)
	if err != nil {
		return err
	}
	switch a.Kind {
	case plan.InstallCLI:
		return env.Store.Install(ctx, env.Source, t, v, env.Target)
	case plan.SwitchCLI:
		return env.Store.Activate(t, v)
	}
	return env.Store.Remove(t, v)
}

func runKrew(ctx context.Context, k *krew.Krew, a plan.Action) ([]plan.Action, error) {
	switch a.Kind {
	case plan.KrewUpdateIndex:
		return nil, k.UpdateIndex(ctx)
	case plan.KrewInstall:
		return []plan.Action{a}, k.Install(ctx, a.Name)
	case plan.KrewUninstall:
		return []plan.Action{a}, k.Uninstall(ctx, a.Name)
	}
	before, err := k.List(ctx)
	if err != nil {
		return nil, err
	}
	if err := k.UpgradeAll(ctx); err != nil {
		return nil, err
	}
	after, err := k.List(ctx)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(after))
	for n := range after {
		names = append(names, n)
	}
	sort.Strings(names)
	var changes []plan.Action
	for _, n := range names {
		if old, ok := before[n]; ok && old != after[n] {
			changes = append(changes, plan.Action{Kind: plan.KrewUpgradeAll, Name: n, From: old, To: after[n]})
		}
	}
	return changes, nil
}

func runHelm(ctx context.Context, h *helm.Helm, a plan.Action) ([]plan.Action, error) {
	one := []plan.Action{a}
	switch a.Kind {
	case plan.HelmRepoAdd:
		return one, h.AddRepo(ctx, a.Name, a.Detail)
	case plan.HelmRepoRemove:
		return one, h.RemoveRepo(ctx, a.Name)
	case plan.HelmRepoUpdate:
		return nil, h.UpdateRepos(ctx)
	case plan.HelmPluginInstall:
		return one, h.InstallPlugin(ctx, a.Detail)
	case plan.HelmPluginUpdate:
		return nil, h.UpdatePlugin(ctx, a.Name)
	}
	return one, h.UninstallPlugin(ctx, a.Name)
}

// ErrLocked means another dittybag holds the lock.
var ErrLocked = errors.New("another dittybag is running")

// Lock takes a non-blocking exclusive flock on <State>/lock. The lock is
// released by unlock or when the process exits.
func Lock(p paths.Paths) (unlock func(), err error) {
	if err := os.MkdirAll(p.State, 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(p.State, "lock"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrLocked
		}
		return nil, err
	}
	return func() { f.Close() }, nil // closing releases the flock
}

// Summary is the outcome of the last sync.
type Summary struct {
	At       time.Time `json:"at"`
	Changes  int       `json:"changes"`
	Failures int       `json:"failures"`
	Errors   []string  `json:"errors,omitempty"`
	Notices  []string  `json:"notices,omitempty"`
}

func summaryPath(p paths.Paths) string { return filepath.Join(p.State, "last-sync.json") }

// WriteSummary stores s atomically in <State>/last-sync.json.
func WriteSummary(p paths.Paths, s Summary) error {
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(p.State, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(p.State, "last-sync-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op after a successful rename
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), summaryPath(p))
}

// ReadSummary returns the last summary, or nil, nil when there is none.
func ReadSummary(p paths.Paths) (*Summary, error) {
	data, err := os.ReadFile(summaryPath(p))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var s Summary
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("%s: %w", summaryPath(p), err)
	}
	return &s, nil
}
