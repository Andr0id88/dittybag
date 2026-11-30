package apply

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Andr0id88/dittybag/internal/catalog"
	"github.com/Andr0id88/dittybag/internal/plan"
	"github.com/Andr0id88/dittybag/internal/version"
)

// slowSource fakes downloads that take time, fail or hang until cancelled,
// and records how many run at once.
type slowSource struct {
	delay   map[string]time.Duration
	fail    map[string]bool
	block   map[string]bool // wait for ctx to be cancelled
	onStart func(name string)

	// together, when set, holds every download until that many are in
	// flight at once; a download still waiting after gateTimeout records
	// gateMissed. It proves overlap without timing the run.
	together   int
	allIn      chan struct{}
	gateMissed atomic.Bool

	mu        sync.Mutex
	inFlight  int
	maxFlight int
	started   []string
}

// gateTimeout is how long a gated download waits for the others: long
// enough for any slow machine, and reached only when downloads do not
// overlap.
const gateTimeout = 10 * time.Second

// gate makes the next downloads wait until n of them run at once.
func (s *slowSource) gate(n int) *slowSource {
	s.together, s.allIn = n, make(chan struct{})
	return s
}

func (s *slowSource) Versions(context.Context, catalog.Tool) ([]version.V, error) { return nil, nil }

func (s *slowSource) Fetch(ctx context.Context, t catalog.Tool, _ version.V, _ catalog.Target, dest string, onProgress func(done, total int64)) error {
	s.mu.Lock()
	s.inFlight++
	s.maxFlight = max(s.maxFlight, s.inFlight)
	s.started = append(s.started, t.Name)
	if s.together > 0 && s.inFlight == s.together {
		close(s.allIn)
		s.together = -1 // open for good
	}
	allIn := s.allIn
	s.mu.Unlock()
	if allIn != nil {
		select {
		case <-allIn:
		case <-time.After(gateTimeout):
			s.gateMissed.Store(true)
		}
	}
	defer func() {
		s.mu.Lock()
		s.inFlight--
		s.mu.Unlock()
	}()
	if s.onStart != nil {
		s.onStart(t.Name)
	}
	if onProgress != nil {
		onProgress(0, 100)
	}
	// Write a partial binary first, as a real extract would.
	for _, b := range t.Binaries {
		if err := os.WriteFile(filepath.Join(dest, b), []byte("#!/bin/sh\n"), 0o755); err != nil {
			return err
		}
	}
	if s.block[t.Name] {
		<-ctx.Done()
		return ctx.Err()
	}
	select {
	case <-time.After(s.delay[t.Name]):
	case <-ctx.Done():
		return ctx.Err()
	}
	if s.fail[t.Name] {
		return errors.New("download failed")
	}
	if onProgress != nil {
		onProgress(100, 100)
	}
	return nil
}

func (s *slowSource) startedTools() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Sorted(slices.Values(s.started))
}

func installAndSwitch(names ...string) plan.Plan {
	var p plan.Plan
	for _, n := range names {
		p.Actions = append(p.Actions,
			plan.Action{Kind: plan.InstallCLI, Name: n, To: "1.0.0"},
			plan.Action{Kind: plan.SwitchCLI, Name: n, To: "1.0.0"})
	}
	return p
}

func parallelEnv(t *testing.T, src *slowSource, parallel int) Env {
	cat, err := catalog.Load()
	if err != nil {
		t.Fatal(err)
	}
	return Env{Store: storeFor(t), Source: src, Catalog: cat, Target: catalog.Target{OS: "linux", Arch: "amd64"}, Parallel: parallel}
}

// finishedOnly collects Finished events and fails the test if on is ever
// called concurrently.
type collector struct {
	t        *testing.T
	busy     atomic.Bool
	events   []Event
	finished []string
}

func (c *collector) on(e Event) {
	if !c.busy.CompareAndSwap(false, true) {
		c.t.Error("on called concurrently")
	}
	time.Sleep(time.Millisecond) // widen the window for overlap
	c.events = append(c.events, e)
	if e.Kind == Finished {
		c.finished = append(c.finished, string(e.Action.Kind)+" "+e.Action.Name)
	}
	c.busy.Store(false)
}

func noVersionDir(t *testing.T, env Env, names ...string) {
	t.Helper()
	for _, n := range names {
		if _, err := os.Stat(env.Store.P.ToolDir(n, "1.0.0")); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s: version dir left behind (%v)", n, err)
		}
	}
	if ents, _ := os.ReadDir(filepath.Join(env.Store.P.Cache, "tmp")); len(ents) != 0 {
		t.Errorf("staging dirs left behind: %v", ents)
	}
}

func TestExecuteDownloadsInParallel(t *testing.T) {
	tools := []string{"k9s", "yq", "helm", "kubectl"}
	// Every download waits until all four run at once: run one after
	// another, the first would wait in vain.
	src := (&slowSource{}).gate(4)
	env := parallelEnv(t, src, 4)
	res := Execute(context.Background(), env, installAndSwitch(tools...), nil)
	if len(res.Failed) != 0 || len(res.Done) != 8 {
		t.Fatalf("%+v", res)
	}
	if src.gateMissed.Load() {
		t.Error("the four downloads never ran at the same time")
	}
	if src.maxFlight > 4 {
		t.Errorf("max in flight = %d, want at most 4", src.maxFlight)
	}
	for _, n := range tools {
		if _, err := os.Lstat(filepath.Join(env.Store.P.Bin, n)); err != nil {
			t.Errorf("%s not activated: %v", n, err)
		}
	}
}

func TestExecuteParallelIsBounded(t *testing.T) {
	tools := []string{"k9s", "yq", "helm", "kubectl", "stern"}
	for _, tc := range []struct{ parallel, want int }{{2, 2}, {0, 3}} {
		// The bound is reached (the first downloads wait for each other)
		// and never passed, however long each download takes.
		src := (&slowSource{delay: map[string]time.Duration{}}).gate(tc.want)
		for _, n := range tools {
			src.delay[n] = 20 * time.Millisecond
		}
		res := Execute(context.Background(), parallelEnv(t, src, tc.parallel), installAndSwitch(tools...), nil)
		if len(res.Failed) != 0 {
			t.Fatalf("%+v", res.Failed)
		}
		if src.gateMissed.Load() {
			t.Errorf("Parallel=%d: %d downloads never ran at once", tc.parallel, tc.want)
		}
		if src.maxFlight > tc.want {
			t.Errorf("Parallel=%d: max in flight = %d, want at most %d", tc.parallel, src.maxFlight, tc.want)
		}
	}
}

func TestFinishedEventsInPlanOrder(t *testing.T) {
	src := &slowSource{delay: map[string]time.Duration{"k9s": 300 * time.Millisecond}}
	env := parallelEnv(t, src, 3)
	c := &collector{t: t}
	p := installAndSwitch("k9s", "yq")
	res := Execute(context.Background(), env, p, c.on)
	if len(res.Failed) != 0 {
		t.Fatalf("%+v", res.Failed)
	}
	want := []string{"InstallCLI k9s", "SwitchCLI k9s", "InstallCLI yq", "SwitchCLI yq"}
	if !slices.Equal(c.finished, want) {
		t.Fatalf("finished = %v, want %v", c.finished, want)
	}
	// yq's download ran while k9s was still downloading.
	yqProgress, k9sDone := -1, -1
	for i, e := range c.events {
		if e.Kind == Progress && e.Action.Name == "yq" && e.Done == 100 && yqProgress < 0 {
			yqProgress = i
		}
		if e.Kind == Finished && e.Action.Name == "k9s" && k9sDone < 0 {
			k9sDone = i
		}
	}
	if yqProgress < 0 || k9sDone < 0 || yqProgress > k9sDone {
		t.Errorf("yq progress at %d, k9s finished at %d: downloads did not overlap", yqProgress, k9sDone)
	}
	for _, e := range c.events {
		if e.Kind == Progress && (e.Total != 100 || e.Action.Kind != plan.InstallCLI) {
			t.Errorf("bad progress event %+v", e)
		}
	}
}

func TestParallelFailureDoesNotAffectOthers(t *testing.T) {
	src := &slowSource{
		delay: map[string]time.Duration{"k9s": 100 * time.Millisecond, "helm": 100 * time.Millisecond},
		fail:  map[string]bool{"yq": true},
	}
	env := parallelEnv(t, src, 3)
	c := &collector{t: t}
	res := Execute(context.Background(), env, installAndSwitch("k9s", "yq", "helm"), c.on)
	if len(res.Done) != 4 || len(res.Failed) != 2 {
		t.Fatalf("%+v", res)
	}
	if f := res.Failed; f[0].Action.Kind != plan.InstallCLI || f[0].Action.Name != "yq" ||
		f[1].Action.Kind != plan.SwitchCLI || !errors.Is(f[1].Err, errSkipped) {
		t.Fatalf("failed = %+v", f)
	}
	for _, n := range []string{"k9s", "helm"} {
		if _, err := os.Lstat(filepath.Join(env.Store.P.Bin, n)); err != nil {
			t.Errorf("%s not activated: %v", n, err)
		}
	}
	noVersionDir(t, env, "yq")
	if _, err := os.Lstat(filepath.Join(env.Store.P.Bin, "yq-1-0-0")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("versioned link for failed yq: %v", err)
	}
}

func TestCancelDuringParallelDownloads(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	src := &slowSource{
		block: map[string]bool{"k9s": true, "helm": true},
		onStart: func(name string) {
			if name == "helm" {
				cancel() // k9s and helm in flight, yq already done, kubectl waiting
			}
		},
	}
	env := parallelEnv(t, src, 2)
	var returned atomic.Bool
	c := &collector{t: t}
	res := Execute(ctx, env, installAndSwitch("k9s", "yq", "helm", "kubectl"), func(e Event) {
		if returned.Load() {
			t.Error("event after Execute returned")
		}
		c.on(e)
	})
	returned.Store(true)
	time.Sleep(50 * time.Millisecond)

	// v0.1 semantics: the running action fails, the next one is
	// interrupted, the rest are not reported.
	if len(res.Done) != 0 || len(res.Failed) != 2 {
		t.Fatalf("%+v", res)
	}
	if f := res.Failed[0]; f.Action.Kind != plan.InstallCLI || f.Action.Name != "k9s" || !errors.Is(f.Err, context.Canceled) {
		t.Errorf("failed[0] = %+v", f)
	}
	if f := res.Failed[1]; f.Action.Kind != plan.SwitchCLI || f.Action.Name != "k9s" || !errors.Is(f.Err, context.Canceled) {
		t.Errorf("failed[1] = %+v", f)
	}
	if got := src.startedTools(); !slices.Equal(got, []string{"helm", "k9s", "yq"}) {
		t.Errorf("started = %v: no new download may start after cancel", got)
	}
	// yq finished downloading but its turn never came: nothing of it stays.
	noVersionDir(t, env, "k9s", "yq", "helm", "kubectl")
	if ents, _ := os.ReadDir(env.Store.P.Bin); len(ents) != 0 {
		t.Errorf("bin dir touched: %v", ents)
	}
	if want := []string{"InstallCLI k9s", "SwitchCLI k9s"}; !slices.Equal(c.finished, want) {
		t.Errorf("finished = %v, want %v", c.finished, want)
	}
}

func TestMoveAsideRunsBeforeLinksWithParallel(t *testing.T) {
	src := &slowSource{}
	env := parallelEnv(t, src, 3)
	bin := filepath.Join(env.Store.P.Bin, "yq")
	if err := os.MkdirAll(env.Store.P.Bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin, []byte("system"), 0o755); err != nil {
		t.Fatal(err)
	}
	p := plan.Plan{Actions: []plan.Action{
		{Kind: plan.MoveAside, Name: "yq", From: bin, To: bin + ".pre-dittybag"},
		{Kind: plan.InstallCLI, Name: "yq", To: "1.0.0"},
		{Kind: plan.SwitchCLI, Name: "yq", To: "1.0.0"},
	}}
	res := Execute(context.Background(), env, p, func(e Event) {
		if e.Kind == Finished && e.Action.Kind == plan.MoveAside {
			if _, err := os.Lstat(filepath.Join(env.Store.P.Bin, "yq-1-0-0")); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("versioned link made before the install's turn: %v", err)
			}
		}
	})
	if len(res.Failed) != 0 || len(res.Done) != 3 {
		t.Fatalf("%+v", res)
	}
	if !env.Store.Owned(bin) {
		t.Error("yq not activated")
	}
	if b, err := os.ReadFile(bin + ".pre-dittybag"); err != nil || string(b) != "system" {
		t.Errorf("moved-aside copy: %q %v", b, err)
	}
}

func TestCancelledPreDownloadNamesTheTool(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	env := parallelEnv(t, &slowSource{}, 1)
	dl := startDownloads(ctx, env, installAndSwitch("k9s"), func(Event) {})
	defer dl.finish(env.Store)
	d := dl.byAction[0]
	if d == nil {
		t.Fatal("no download for k9s")
	}
	err := d.wait()
	if !errors.Is(err, context.Canceled) || err.Error() != "fetch k9s 1.0.0: context canceled" {
		t.Errorf("err = %v", err)
	}
}

func TestCancelKeepsVersionDirsThatExistedBefore(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	src := &slowSource{block: map[string]bool{"k9s": true}}
	env := parallelEnv(t, src, 2)
	yq, _ := env.Catalog.Get("yq")
	if err := env.Store.Download(context.Background(), src, yq, version.V{Major: 1}, env.Target, nil); err != nil {
		t.Fatal(err)
	}
	src.onStart = func(name string) {
		if name == "k9s" {
			cancel()
		}
	}
	res := Execute(ctx, env, installAndSwitch("k9s", "yq"), nil)
	if len(res.Done) != 0 || len(res.Failed) == 0 {
		t.Fatalf("%+v", res)
	}
	if _, err := os.Stat(env.Store.P.ToolDir("yq", "1.0.0")); err != nil {
		t.Errorf("pre-existing yq 1.0.0 removed by a cancelled run: %v", err)
	}
	noVersionDir(t, env, "k9s")
}
