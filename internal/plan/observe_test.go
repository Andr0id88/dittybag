package plan

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Andr0id88/dittybag/internal/catalog"
	"github.com/Andr0id88/dittybag/internal/config"
	"github.com/Andr0id88/dittybag/internal/helm"
	"github.com/Andr0id88/dittybag/internal/paths"
	"github.com/Andr0id88/dittybag/internal/runner"
	"github.com/Andr0id88/dittybag/internal/store"
	"github.com/Andr0id88/dittybag/internal/version"
)

type fakeSrc struct {
	mu     sync.Mutex
	called map[string]bool
	err    error
}

func (f *fakeSrc) Versions(_ context.Context, t catalog.Tool) ([]version.V, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.called[t.Name] = true
	if f.err != nil {
		return nil, f.err
	}
	return vs("1.0.0"), nil
}

func (f *fakeSrc) Fetch(context.Context, catalog.Tool, version.V, catalog.Target, string) error {
	return nil
}

func testStore(t *testing.T) store.Store {
	d := t.TempDir()
	return store.Store{P: paths.Paths{Home: d, Data: d + "/data", Bin: d + "/bin", KrewRoot: d + "/krew"}}
}

func noPath(string) (string, error) { return "", errors.New("not found") }

func TestObserveRecordsHelmError(t *testing.T) {
	cat, err := catalog.Load()
	if err != nil {
		t.Fatal(err)
	}
	f := &runner.Fake{Results: map[string]runner.Result{
		"helm repo list -o json": {Stderr: "Error: boom", Err: errors.New("exit 1")},
	}}
	cfg := &config.Config{Version: 1}
	st := Observe(context.Background(), cfg, cat, testStore(t), &fakeSrc{called: map[string]bool{}}, nil, &helm.Helm{R: f, Bin: "/b/helm"}, noPath)
	if st.HelmErr == nil || st.HelmRepos != nil {
		t.Fatalf("%v %v", st.HelmErr, st.HelmRepos)
	}
}

func TestObserveOnlyFetchesConfiguredAndFlagsUnknown(t *testing.T) {
	cat, err := catalog.Load()
	if err != nil {
		t.Fatal(err)
	}
	src := &fakeSrc{called: map[string]bool{}}
	cfg := &config.Config{Version: 1, CLIs: map[string]config.Policy{
		"k9s": {Kind: config.TrackLatest}, "nosuchtool": {Kind: config.TrackLatest}}}
	st := Observe(context.Background(), cfg, cat, testStore(t), src, nil, nil, noPath)
	if len(src.called) != 1 || !src.called["k9s"] {
		t.Fatalf("fetched %v", src.called)
	}
	if len(st.CLIs["k9s"].Available) != 1 || st.CLIs["nosuchtool"].Err == nil {
		t.Fatalf("%+v", st.CLIs)
	}
	if st.HaveKubectl || st.HaveHelm || st.KrewPresent {
		t.Fatalf("%+v", st)
	}
}

func TestObserveSourceErrorAndLookPath(t *testing.T) {
	cat, _ := catalog.Load()
	src := &fakeSrc{called: map[string]bool{}, err: errors.New("rate limited")}
	cfg := &config.Config{Version: 1, CLIs: map[string]config.Policy{"k9s": {Kind: config.TrackLatest}}}
	lp := func(n string) (string, error) {
		if n == "helm" {
			return "/usr/bin/helm", nil
		}
		return "", errors.New("no")
	}
	st := Observe(context.Background(), cfg, cat, testStore(t), src, nil, nil, lp)
	if st.CLIs["k9s"].Err == nil || !st.HaveHelm || st.HaveKubectl {
		t.Fatalf("%+v", st)
	}
}

func TestObservePinnedSkipsVersionFetch(t *testing.T) {
	cat, _ := catalog.Load()
	src := &fakeSrc{called: map[string]bool{}, err: errors.New("rate limited")}
	cfg := &config.Config{Version: 1, CLIs: map[string]config.Policy{"k9s": {Kind: config.Pin, Pin: v("0.50.6")}}}
	st := Observe(context.Background(), cfg, cat, testStore(t), src, nil, nil, noPath)
	if st.CLIs["k9s"].Err != nil || src.called["k9s"] {
		t.Fatalf("%+v called=%v", st.CLIs["k9s"], src.called)
	}
	p := Build(cfg, st, Sync, Removals{})
	if len(p.Errors) != 0 || len(p.Actions) != 2 {
		t.Fatalf("%+v", p)
	}
}

// slowSrc answers after a delay; tools named in fail get an error.
type slowSrc struct {
	delay         time.Duration
	fail          map[string]bool
	inFlight, max atomic.Int32
}

func (s *slowSrc) Versions(_ context.Context, t catalog.Tool) ([]version.V, error) {
	n := s.inFlight.Add(1)
	defer s.inFlight.Add(-1)
	for {
		m := s.max.Load()
		if n <= m || s.max.CompareAndSwap(m, n) {
			break
		}
	}
	time.Sleep(s.delay)
	if s.fail[t.Name] {
		return nil, errors.New(t.Name + " rate limited")
	}
	return vs("1.0.0", "1.1.0"), nil
}

func (s *slowSrc) Fetch(context.Context, catalog.Tool, version.V, catalog.Target, string) error {
	return nil
}

func TestObserveFetchesConcurrently(t *testing.T) {
	cat, _ := catalog.Load()
	const delay = 300 * time.Millisecond
	src := &slowSrc{delay: delay, fail: map[string]bool{"stern": true}}
	cfg := &config.Config{Version: 1, CLIs: map[string]config.Policy{}}
	for _, n := range []string{"k9s", "kubectx", "stern", "helm"} {
		cfg.CLIs[n] = config.Policy{Kind: config.TrackLatest}
	}
	start := time.Now()
	st := Observe(context.Background(), cfg, cat, testStore(t), src, nil, nil, noPath)
	if el := time.Since(start); el >= 3*delay {
		t.Fatalf("4 fetches took %v, want about one delay (%v)", el, delay)
	}
	for _, n := range []string{"k9s", "kubectx", "helm"} {
		if cs := st.CLIs[n]; cs.Err != nil || len(cs.Available) != 2 {
			t.Fatalf("%s: %+v", n, cs)
		}
	}
	if cs := st.CLIs["stern"]; cs.Err == nil || !strings.Contains(cs.Err.Error(), "stern rate limited") {
		t.Fatalf("stern: %+v", cs)
	}

	// At most four at a time.
	for _, n := range []string{"kubectl", "talosctl", "kustomize", "yq"} {
		cfg.CLIs[n] = config.Policy{Kind: config.TrackLatest}
	}
	src = &slowSrc{delay: 50 * time.Millisecond}
	Observe(context.Background(), cfg, cat, testStore(t), src, nil, nil, noPath)
	if got := src.max.Load(); got != 4 {
		t.Fatalf("max concurrent fetches = %d, want 4", got)
	}
}
