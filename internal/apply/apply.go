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
	"sync"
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
	// Parallel bounds concurrent CLI downloads; 0 means DefaultParallel.
	Parallel int
}

// DefaultParallel is the download concurrency when Env.Parallel is 0.
const DefaultParallel = 3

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

// EventKind says what an Event reports.
type EventKind int

const (
	// Started: an action began (for an InstallCLI, its download).
	Started EventKind = iota
	// Progress: bytes downloaded so far for an InstallCLI.
	Progress
	// Finished: a visible change or a failure, as recorded in Result.
	Finished
	// Unchanged: the action ran and changed nothing (a krew index, helm
	// repo or plugin refresh, or a krew upgrade with nothing newer). It is
	// not recorded in Result.
	Unchanged
)

// Event reports the progress of Execute. Done and Total are bytes for
// Progress (Total is -1 when unknown); Err is set on a failed Finished.
// Step is the index in the plan of the action the event belongs to; the
// changes of a krew upgrade all carry the upgrade's step.
type Event struct {
	Action      plan.Action
	Kind        EventKind
	Step        int
	Done, Total int64
	Err         error
}

// Execute runs the actions in order and keeps going after a failure, except
// that a failed InstallCLI skips that CLI's SwitchCLI and a failed
// BootstrapKrew skips every krew action.
//
// The downloads of all InstallCLI actions start up front, at most
// env.Parallel at a time, and only stage version dirs in the tools dir.
// Everything else, including an install's versioned links, happens at the
// action's turn in plan order, so a failed download fails just its own
// action and its switch.
//
// on, if set, receives events from one goroutine at a time: Started when an
// action (or its download) begins, Progress while a download runs, and
// Finished once per failed action and per visible change, in plan order.
// An action that ran without a visible change ends with Unchanged instead,
// at its place in the same order, so every action that had its turn ends
// in Finished or Unchanged. No event is delivered after Execute returns.
//
// On cancel no new download starts, running ones abort and the first action
// not yet run fails as interrupted; the rest are not reported. A download
// whose action never got its turn is removed again.
func Execute(ctx context.Context, env Env, p plan.Plan, on func(Event)) Result {
	var mu sync.Mutex
	emit := func(e Event) {
		if on == nil {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		on(e)
	}
	var res Result
	report := func(step int, a plan.Action, err error) {
		if err != nil {
			res.Failed = append(res.Failed, Failure{a, err})
		} else {
			res.Done = append(res.Done, a)
		}
		emit(Event{Action: a, Kind: Finished, Step: step, Err: err})
	}
	dl := startDownloads(ctx, env, p, emit)
	defer dl.finish(env.Store)

	failedInstall := map[string]bool{}
	krewDead := false
	for i, a := range p.Actions {
		if err := ctx.Err(); err != nil {
			report(i, a, fmt.Errorf("interrupted: %w", err))
			break
		}
		switch {
		case a.Kind == plan.SwitchCLI && failedInstall[a.Name]:
			report(i, a, errSkipped)
			continue
		case isKrew(a.Kind) && krewDead:
			report(i, a, errors.New("skipped: krew bootstrap failed"))
			continue
		}
		var changes []plan.Action
		var err error
		if d := dl.byAction[i]; d != nil {
			// Started and Progress came from the download; the version
			// dir is in place, so Install only adds the versioned links.
			err = d.wait()
			if err == nil {
				changes, err = run(ctx, env, a, nil)
			}
		} else {
			emit(Event{Action: a, Kind: Started, Step: i})
			changes, err = run(ctx, env, a, progressTo(emit, i, a))
		}
		if err != nil {
			switch a.Kind {
			case plan.InstallCLI:
				failedInstall[a.Name] = true
			case plan.BootstrapKrew:
				krewDead = true
			}
			report(i, a, err)
			continue
		}
		if len(changes) == 0 {
			emit(Event{Action: a, Kind: Unchanged, Step: i})
		}
		for _, c := range changes {
			report(i, c, nil)
		}
	}
	return res
}

func progressTo(emit func(Event), step int, a plan.Action) func(done, total int64) {
	return func(done, total int64) {
		emit(Event{Action: a, Kind: Progress, Step: step, Done: done, Total: total})
	}
}

// download is an InstallCLI fetched ahead of its turn.
type download struct {
	a        plan.Action
	step     int
	t        catalog.Tool
	v        version.V
	done     chan struct{}
	err      error // set before done is closed
	consumed bool  // its action had its turn; only Execute's loop touches it
}

func (d *download) wait() error {
	<-d.done
	d.consumed = true
	return d.err
}

type downloads struct {
	byAction map[int]*download // by index in the plan
	list     []*download
	cancel   context.CancelFunc
	wg       sync.WaitGroup
}

// startDownloads fetches, in plan order and at most env.Parallel at a time,
// every InstallCLI whose version dir does not exist yet. An action whose tool
// or version cannot be resolved is left to its turn, which reports the error.
func startDownloads(ctx context.Context, env Env, p plan.Plan, emit func(Event)) *downloads {
	ctx, cancel := context.WithCancel(ctx)
	dl := &downloads{byAction: map[int]*download{}, cancel: cancel}
	seen := map[string]bool{}
	for i, a := range p.Actions {
		if a.Kind != plan.InstallCLI || seen[a.Name+" "+a.To] {
			continue
		}
		t, ok := env.Catalog.Get(a.Name)
		if !ok {
			continue
		}
		v, err := version.Parse(a.To)
		if err != nil {
			continue
		}
		if have, err := env.Store.HasVersion(t, v); err != nil || have {
			continue
		}
		seen[a.Name+" "+a.To] = true
		d := &download{a: a, step: i, t: t, v: v, done: make(chan struct{})}
		dl.byAction[i] = d
		dl.list = append(dl.list, d)
	}
	n := env.Parallel
	if n <= 0 {
		n = DefaultParallel
	}
	sem := make(chan struct{}, n)
	dl.wg.Add(1)
	go func() {
		defer dl.wg.Done()
		for _, d := range dl.list {
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
			}
			if err := ctx.Err(); err != nil {
				d.err = fmt.Errorf("fetch %s %s: %w", d.t.Name, d.v, err)
				close(d.done)
				continue
			}
			dl.wg.Add(1)
			go func() {
				defer dl.wg.Done()
				defer func() { <-sem }()
				emit(Event{Action: d.a, Kind: Started, Step: d.step})
				d.err = env.Store.Download(ctx, env.Source, d.t, d.v, env.Target, progressTo(emit, d.step, d.a))
				close(d.done)
			}()
		}
	}()
	return dl
}

// finish stops and waits for every download, then removes the version dirs
// that were downloaded for actions that never had their turn (the run was
// cancelled), so a cancelled run leaves what v0.1 would have left.
func (dl *downloads) finish(s store.Store) {
	dl.cancel()
	dl.wg.Wait()
	for _, d := range dl.list {
		if !d.consumed && d.err == nil {
			// Best effort: a leftover is a complete, verified version.
			_ = s.Remove(d.t, d.v)
		}
	}
}

func isKrew(k plan.Kind) bool {
	switch k {
	case plan.KrewUpdateIndex, plan.KrewInstall, plan.KrewUpgradeAll, plan.KrewUninstall:
		return true
	}
	return false
}

// run performs one action and returns the visible changes it made.
// onProgress follows an InstallCLI's download.
func run(ctx context.Context, env Env, a plan.Action, onProgress func(done, total int64)) ([]plan.Action, error) {
	one := []plan.Action{a}
	switch a.Kind {
	case plan.InstallCLI, plan.SwitchCLI, plan.RemoveCLI, plan.DeactivateCLI:
		return one, runCLI(ctx, env, a, onProgress)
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

func runCLI(ctx context.Context, env Env, a plan.Action, onProgress func(done, total int64)) error {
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
		return env.Store.Install(ctx, env.Source, t, v, env.Target, onProgress)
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
