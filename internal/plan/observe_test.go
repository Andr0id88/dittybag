package plan

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Andr0id88/kgear/internal/catalog"
	"github.com/Andr0id88/kgear/internal/config"
	"github.com/Andr0id88/kgear/internal/helm"
	"github.com/Andr0id88/kgear/internal/paths"
	"github.com/Andr0id88/kgear/internal/runner"
	"github.com/Andr0id88/kgear/internal/store"
	"github.com/Andr0id88/kgear/internal/version"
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

func (f *fakeSrc) Fetch(context.Context, catalog.Tool, version.V, catalog.Target, string, func(done, total int64)) error {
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
	st := Observe(context.Background(), cfg, cat, testStore(t), &fakeSrc{called: map[string]bool{}}, nil, &helm.Helm{R: f, Bin: "/b/helm"}, noPath, nil)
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
	st := Observe(context.Background(), cfg, cat, testStore(t), src, nil, nil, noPath, nil)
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
	st := Observe(context.Background(), cfg, cat, testStore(t), src, nil, nil, lp, nil)
	if st.CLIs["k9s"].Err == nil || !st.HaveHelm || st.HaveKubectl {
		t.Fatalf("%+v", st)
	}
}

func TestObservePinnedSkipsVersionFetch(t *testing.T) {
	cat, _ := catalog.Load()
	src := &fakeSrc{called: map[string]bool{}, err: errors.New("rate limited")}
	cfg := &config.Config{Version: 1, CLIs: map[string]config.Policy{"k9s": {Kind: config.Pin, Pin: v("0.50.6")}}}
	st := Observe(context.Background(), cfg, cat, testStore(t), src, nil, nil, noPath, nil)
	if st.CLIs["k9s"].Err != nil || src.called["k9s"] {
		t.Fatalf("%+v called=%v", st.CLIs["k9s"], src.called)
	}
	p := Build(cfg, st, Sync, Removals{})
	if len(p.Errors) != 0 || len(p.Actions) != 2 {
		t.Fatalf("%+v", p)
	}
}

// slowSrc answers after a delay; tools named in fail get an error. With
// together set, each lookup first waits (up to 10s, then records missed)
// until that many run at once: proof of overlap that does not time the run.
type slowSrc struct {
	delay         time.Duration
	fail          map[string]bool
	inFlight, max atomic.Int32
	together      int32
	allIn         chan struct{}
	once          sync.Once
	missed        atomic.Bool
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
	if s.allIn != nil {
		if n >= s.together {
			s.once.Do(func() { close(s.allIn) })
		}
		select {
		case <-s.allIn:
		case <-time.After(10 * time.Second):
			s.missed.Store(true)
		}
	}
	time.Sleep(s.delay)
	if s.fail[t.Name] {
		return nil, errors.New(t.Name + " rate limited")
	}
	return vs("1.0.0", "1.1.0"), nil
}

func (s *slowSrc) Fetch(context.Context, catalog.Tool, version.V, catalog.Target, string, func(done, total int64)) error {
	return nil
}

func TestObserveFetchesConcurrently(t *testing.T) {
	cat, _ := catalog.Load()
	// The four lookups wait for each other: one after another, the first
	// would wait in vain.
	src := &slowSrc{fail: map[string]bool{"stern": true}, together: 4, allIn: make(chan struct{})}
	cfg := &config.Config{Version: 1, CLIs: map[string]config.Policy{}}
	for _, n := range []string{"k9s", "kubectx", "stern", "helm"} {
		cfg.CLIs[n] = config.Policy{Kind: config.TrackLatest}
	}
	st := Observe(context.Background(), cfg, cat, testStore(t), src, nil, nil, noPath, nil)
	if src.missed.Load() {
		t.Fatal("the 4 lookups never ran at the same time")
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
	src = &slowSrc{delay: 20 * time.Millisecond, together: 4, allIn: make(chan struct{})}
	Observe(context.Background(), cfg, cat, testStore(t), src, nil, nil, noPath, nil)
	if got := src.max.Load(); got > 4 || src.missed.Load() {
		t.Fatalf("max concurrent fetches = %d (4 at once reached: %v), want 4", got, !src.missed.Load())
	}
}

// sysLook finds the named binaries under dir.
func sysLook(dir string, names ...string) func(string) (string, error) {
	return func(n string) (string, error) {
		for _, x := range names {
			if x == n {
				return dir + "/" + n, nil
			}
		}
		return "", errors.New("not found")
	}
}

func TestObserveDetectsSystemCopy(t *testing.T) {
	cat, _ := catalog.Load()
	f := &runner.Fake{Results: map[string]runner.Result{
		"helm version --short":     {Stdout: "v3.19.0+g3d8990f\n"},
		"k9s version --short":      {Stdout: "garbage\n"},
		"kubectl version --client": {Err: errors.New("exit 1")},
	}}
	cfg := &config.Config{Version: 1, CLIs: map[string]config.Policy{"helm": {Kind: config.TrackMinor, Major: 3, Minor: 19}}}
	sys := &SystemProbe{R: f, LookPath: sysLook("/usr/local/bin", "helm", "k9s", "kubectl")}
	st := Observe(context.Background(), cfg, cat, testStore(t), &fakeSrc{called: map[string]bool{}}, nil, nil, noPath, sys)
	helm := st.CLIs["helm"]
	if helm.Err != nil || helm.System == nil || helm.System.Path != "/usr/local/bin/helm" ||
		helm.System.Version == nil || helm.System.Version.String() != "3.19.0" {
		t.Fatalf("helm: %+v sys=%+v", helm, helm.System)
	}
	// Unticked tools with a system copy are reported too; an unreadable
	// version leaves Version nil and is not an error.
	for _, n := range []string{"k9s", "kubectl"} {
		cs, ok := st.CLIs[n]
		if !ok || cs.Err != nil || cs.System == nil || cs.System.Version != nil {
			t.Fatalf("%s: %+v present=%v", n, cs, ok)
		}
	}
	if _, ok := st.CLIs["stern"]; ok {
		t.Fatal("stern reported without a system copy")
	}
}

func TestObserveIgnoresOwnedSystemCopy(t *testing.T) {
	cat, _ := catalog.Load()
	s := testStore(t)
	tool, _ := cat.Get("k9s")
	ver := v("0.50.6")
	dir := s.P.ToolDir("k9s", ver.String())
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "k9s"), []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(s.P.Bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := s.Activate(tool, ver); err != nil {
		t.Fatal(err)
	}
	f := &runner.Fake{Results: map[string]runner.Result{}}
	sys := &SystemProbe{R: f, LookPath: sysLook(s.P.Bin, "k9s")}
	cfg := &config.Config{Version: 1, CLIs: map[string]config.Policy{"k9s": {Kind: config.Pin, Pin: ver}}}
	st := Observe(context.Background(), cfg, cat, s, &fakeSrc{called: map[string]bool{}}, nil, nil, noPath, sys)
	if cs := st.CLIs["k9s"]; cs.System != nil || cs.Err != nil {
		t.Fatalf("owned link reported as system copy: %+v", cs)
	}
	if len(f.Calls) != 0 {
		t.Fatalf("ran %v", f.Calls)
	}
}

func TestObserveSystemLookupErrorIsNotAnError(t *testing.T) {
	cat, _ := catalog.Load()
	sys := &SystemProbe{R: &runner.Fake{}, LookPath: func(string) (string, error) { return "", errors.New("permission denied") }}
	cfg := &config.Config{Version: 1, CLIs: map[string]config.Policy{"k9s": {Kind: config.Pin, Pin: v("0.50.6")}}}
	st := Observe(context.Background(), cfg, cat, testStore(t), &fakeSrc{called: map[string]bool{}}, nil, nil, noPath, sys)
	if cs := st.CLIs["k9s"]; cs.System != nil || cs.Err != nil {
		t.Fatalf("%+v", cs)
	}
}

func TestObserveIgnoresLinkToManagedLink(t *testing.T) {
	cat, _ := catalog.Load()
	s := testStore(t)
	tool, _ := cat.Get("k9s")
	ver := v("0.50.6")
	dir := s.P.ToolDir("k9s", ver.String())
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "k9s"), []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(s.P.Bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := s.Activate(tool, ver); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(s.P.Home, "usrbin")
	if err := os.MkdirAll(other, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(s.P.Bin, "k9s"), filepath.Join(other, "k9s")); err != nil {
		t.Fatal(err)
	}
	f := &runner.Fake{Results: map[string]runner.Result{}}
	sys := &SystemProbe{R: f, LookPath: sysLook(other, "k9s")}
	cfg := &config.Config{Version: 1, CLIs: map[string]config.Policy{"k9s": {Kind: config.Pin, Pin: ver}}}
	st := Observe(context.Background(), cfg, cat, s, &fakeSrc{called: map[string]bool{}}, nil, nil, noPath, sys)
	if cs := st.CLIs["k9s"]; cs.System != nil {
		t.Fatalf("link to the managed link reported as system copy: %+v", cs.System)
	}
}

// The TUI asks for pinned tools' releases too, so it can say what is newer;
// a failed lookup is not an error there, since the pin needs no release list.
func TestObserveIncludePinned(t *testing.T) {
	cat, _ := catalog.Load()
	cfg := &config.Config{Version: 1, CLIs: map[string]config.Policy{"k9s": {Kind: config.Pin, Pin: v("0.50.6")}}}
	src := &fakeSrc{called: map[string]bool{}}
	st := ObserveWith(context.Background(), ObserveOptions{IncludePinned: true}, cfg, cat, testStore(t), src, nil, nil, noPath, nil)
	if cs := st.CLIs["k9s"]; !src.called["k9s"] || len(cs.Available) != 1 || cs.Err != nil || cs.AvailableErr != nil {
		t.Fatalf("%+v called=%v", cs, src.called)
	}
	src = &fakeSrc{called: map[string]bool{}, err: errors.New("rate limited")}
	st = ObserveWith(context.Background(), ObserveOptions{IncludePinned: true}, cfg, cat, testStore(t), src, nil, nil, noPath, nil)
	cs := st.CLIs["k9s"]
	if cs.Err != nil || cs.AvailableErr == nil || len(cs.Available) != 0 {
		t.Fatalf("failed lookup for a pin: %+v", cs)
	}
	if p := Build(cfg, st, Apply, Removals{}); len(p.Errors) != 0 || len(p.Actions) != 2 {
		t.Fatalf("a failed lookup blocks the pin: %+v", p)
	}
	// Tracked tools still fail as before.
	cfg.CLIs["k9s"] = config.Policy{Kind: config.TrackLatest}
	st = ObserveWith(context.Background(), ObserveOptions{IncludePinned: true}, cfg, cat, testStore(t), src, nil, nil, noPath, nil)
	if st.CLIs["k9s"].Err == nil {
		t.Fatalf("tracked lookup failure lost: %+v", st.CLIs["k9s"])
	}
}

type datedSrc struct{ fakeSrc }

func (d *datedSrc) VersionsDated(ctx context.Context, t catalog.Tool) ([]version.V, map[version.V]time.Time, error) {
	vs, err := d.Versions(ctx, t)
	return vs, map[version.V]time.Time{v("1.0.0"): time.Unix(100, 0)}, err
}

// A source that knows release dates passes them to the state.
func TestObserveKeepsReleaseDates(t *testing.T) {
	cat, _ := catalog.Load()
	cfg := &config.Config{Version: 1, CLIs: map[string]config.Policy{"k9s": {Kind: config.TrackLatest}}}
	st := Observe(context.Background(), cfg, cat, testStore(t), &datedSrc{fakeSrc{called: map[string]bool{}}}, nil, nil, noPath, nil)
	if cs := st.CLIs["k9s"]; len(cs.Available) != 1 || !cs.Released[v("1.0.0")].Equal(time.Unix(100, 0)) {
		t.Fatalf("%+v", cs)
	}
}
