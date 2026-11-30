package tui

import (
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/Andr0id88/kgear/internal/apply"
	"github.com/Andr0id88/kgear/internal/config"
	"github.com/Andr0id88/kgear/internal/krew"
)

// A save refused because the config changed on disk writes nothing and,
// from s, applies nothing; the draft stays.
func TestSaveRefusedWhenConfigChanged(t *testing.T) {
	for _, c := range []struct {
		err  error
		want string
	}{
		{ErrConfigChanged, "config changed outside kgear; press r to reload"},
		{fmt.Errorf("save: %w", apply.ErrLocked), "a sync is running, try again shortly"},
	} {
		t.Run(c.want, func(t *testing.T) {
			d, st := removalState(t)
			f := &fakes{saveFn: func() error { return c.err }}
			d = f.deps(d)
			m := press(t, moveTo(t, newTestModel(t, d, st), "k9s"), "space")
			m = pressDrive(t, m, "w")
			if m.status != c.want || !m.dirty() {
				t.Fatalf("w: status %q dirty %v", m.status, m.dirty())
			}
			m = pressDrive(t, press(t, m, "s"), "y")
			if got := f.order(); !reflect.DeepEqual(got, []string{"save", "save"}) {
				t.Fatalf("calls %v: apply started", got)
			}
			if m.mode != modeBrowse || m.status != c.want || !m.dirty() || len(m.Removals().CLIs) != 1 {
				t.Fatalf("s y: mode %v status %q dirty %v removals %v", m.mode, m.status, m.dirty(), m.Removals())
			}
			if v := plain(view(m)); !strings.Contains(v, c.want) {
				t.Fatalf("message not shown:\n%s", v)
			}
		})
	}
}

// diskFake is the config on disk as LoadConfig reports it.
type diskFake struct {
	mu      sync.Mutex
	cfg     *config.Config
	changed bool
	adopted []*config.Config
	loads   int
}

func (f *diskFake) deps(d Deps) Deps {
	d.LoadConfig = func() (*config.Config, bool, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.loads++
		return f.cfg, f.changed, nil
	}
	d.AdoptConfig = func(c *config.Config) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.adopted = append(f.adopted, c)
		f.changed = false
	}
	return d
}

func otherConfig(t *testing.T) *config.Config {
	return &config.Config{Version: 1, CLIs: map[string]config.Policy{
		"kubectl":  pinned(t, "1.34.2"),
		"talosctl": {Kind: config.TrackMinor, Major: 1, Minor: 11},
	}}
}

// r with a clean session adopts the config on disk at once.
func TestReloadCleanSession(t *testing.T) {
	d, st := kubectlInstalled(t)
	disk := &diskFake{cfg: otherConfig(t), changed: true}
	m := newTestModel(t, disk.deps(d), st)
	m = press(t, moveTo(t, m, "argocd"), "space", "ctrl+z") // an undo step, no change
	m = pressDrive(t, m, "r")
	if len(disk.adopted) != 1 || disk.adopted[0] != disk.cfg {
		t.Fatalf("adopted %v", disk.adopted)
	}
	for name, c := range map[string]*config.Config{"saved": m.saved, "draft": m.draft, "initial": m.initial} {
		if !config.Equal(c, disk.cfg) {
			t.Errorf("%s = %+v", name, c)
		}
	}
	if m.dirty() || len(m.undo)+len(m.redo) != 0 || m.status != "reloaded the config from disk" {
		t.Fatalf("dirty %v undo %d redo %d status %q", m.dirty(), len(m.undo), len(m.redo), m.status)
	}
	// Unchanged: r checks again and adopts nothing.
	m = pressDrive(t, m, "r")
	if len(disk.adopted) != 1 || disk.loads != 2 {
		t.Fatalf("adopted %d loads %d", len(disk.adopted), disk.loads)
	}
}

// r with unsaved changes asks; no keeps them, yes reloads.
func TestReloadDirtySessionAsks(t *testing.T) {
	d, st := kubectlInstalled(t)
	disk := &diskFake{cfg: otherConfig(t), changed: true}
	m := newTestModel(t, disk.deps(d), st)
	m = press(t, moveTo(t, m, "argocd"), "space")
	m = pressDrive(t, m, "r")
	if m.mode != modeAsk || !strings.Contains(plain(view(m)), "Config changed on disk. Reload and discard your changes? [y/N]") {
		t.Fatalf("no question:\n%s", plain(view(m)))
	}
	m = pressDrive(t, m, "n")
	if _, ok := m.draft.CLIs["argocd"]; !ok || len(disk.adopted) != 0 || m.mode != modeBrowse {
		t.Fatalf("n: draft %v adopted %d", m.draft.CLIs, len(disk.adopted))
	}
	m = pressDrive(t, pressDrive(t, m, "r"), "y")
	if _, ok := m.draft.CLIs["argocd"]; ok || len(disk.adopted) != 1 || !config.Equal(m.draft, disk.cfg) || m.dirty() {
		t.Fatalf("y: draft %v adopted %d", m.draft.CLIs, len(disk.adopted))
	}
	if len(m.undo) != 0 {
		t.Fatalf("undo kept %d steps", len(m.undo))
	}
}

// Pending removals saved with w count as unsaved work: r asks first.
func TestReloadWithPendingRemovalsAsks(t *testing.T) {
	d, st := kubectlInstalled(t)
	f := &fakes{}
	disk := &diskFake{cfg: otherConfig(t)}
	m := newTestModel(t, disk.deps(f.deps(d)), st)
	m = pressDrive(t, press(t, moveTo(t, m, "kubectl"), "space"), "w")
	disk.changed = true
	if m = pressDrive(t, m, "r"); m.mode != modeAsk {
		t.Fatalf("mode %v status %q", m.mode, m.status)
	}
}

func TestQuitAsksAboutUnappliedRemovals(t *testing.T) {
	d, st := kubectlInstalled(t)
	d.Config.CLIs["k9s"] = config.Policy{Kind: config.TrackLatest}
	st.CLIs["k9s"] = st.CLIs["kubectl"]
	f := &fakes{}
	m := newTestModel(t, f.deps(d), st)
	m = press(t, moveTo(t, m, "kubectl"), "space")
	m = pressDrive(t, press(t, moveTo(t, m, "k9s"), "space"), "w")
	if m.dirty() {
		t.Fatal("dirty after w")
	}
	m, cmd := pressCmd(t, m, "q")
	if cmd != nil || !strings.Contains(plain(view(m)), "2 removals have not been applied. Quit anyway? [y/N]") {
		t.Fatalf("no question:\n%s", plain(view(m)))
	}
	if _, cmd := pressCmd(t, m, "y"); cmd == nil || !isQuit(cmd) {
		t.Fatal("y did not quit")
	}
}

// A asks before ticking more than 20 rows.
func TestTickAllAsksAboveTwenty(t *testing.T) {
	d, st := kubectlInstalled(t)
	m := newTestModel(t, d, st)
	var idx []krew.IndexEntry
	for i := range 25 {
		idx = append(idx, krew.IndexEntry{Name: fmt.Sprintf("plugin%02d", i)})
	}
	m = press(t, update(t, m, krewIndexMsg{entries: idx}), fmt.Sprint(tabKrew+1))
	n := 0
	for _, r := range m.visibleRows() {
		if !r.ticked {
			n++
		}
	}
	if n <= askTickAbove {
		t.Fatalf("only %d unticked rows", n)
	}
	m = press(t, m, "A")
	if m.mode != modeAsk || !strings.Contains(plain(view(m)), fmt.Sprintf("Tick %d rows? [y/N]", n)) {
		t.Fatalf("no question:\n%s", plain(view(m)))
	}
	if m = press(t, m, "n"); len(m.draft.Krew.Plugins) != 0 {
		t.Fatalf("n ticked: %d", len(m.draft.Krew.Plugins))
	}
	if m = press(t, m, "A", "y"); len(m.draft.Krew.Plugins) != n {
		t.Fatalf("y ticked %d, want %d", len(m.draft.Krew.Plugins), n)
	}
	// Twenty or fewer tick at once.
	m = press(t, m, "ctrl+z", "/")
	m = press(t, typeText(t, m, "plugin0"), "enter", "A")
	if m.mode == modeAsk || len(m.draft.Krew.Plugins) != 10 {
		t.Fatalf("mode %v ticked %d", m.mode, len(m.draft.Krew.Plugins))
	}
}
