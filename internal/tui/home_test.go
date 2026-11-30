package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/Andr0id88/kgear/internal/apply"
	"github.com/Andr0id88/kgear/internal/config"
	"github.com/Andr0id88/kgear/internal/doctor"
	"github.com/Andr0id88/kgear/internal/plan"
	"github.com/Andr0id88/kgear/internal/takeover"
	"github.com/Andr0id88/kgear/internal/version"
)

// cleanHome: kubectl pinned, installed and current; nothing to do.
func cleanHome(t *testing.T) (Deps, plan.State) {
	t.Helper()
	v := mustV(t, "1.34.2")
	cfg := &config.Config{Version: 1, CLIs: map[string]config.Policy{"kubectl": pinned(t, "1.34.2")}}
	st := plan.State{
		CLIs:        map[string]plan.CLIState{"kubectl": {Installed: []version.V{v}, Active: &v, Available: []version.V{v}}},
		HaveKubectl: true,
	}
	d := Deps{Config: cfg, Catalog: testCatalog(t),
		Doctor: func(context.Context, doctor.Scope) ([]doctor.Check, error) {
			return []doctor.Check{{Name: "config", Status: doctor.OK}}, nil
		}}
	return d, st
}

// homeAt is the model on Home at 80x24 with st observed and, unless a
// tweak changes it, every async load done and in good shape: local and
// cluster checks passed, cron on, no old copies.
func homeAt(t *testing.T, d Deps, st plan.State, tweaks ...func(*Model)) Model {
	t.Helper()
	if d.Catalog == nil {
		d.Catalog = testCatalog(t)
	}
	m := New(d)
	m.healthDelay, m.frameEvery = time.Millisecond, time.Millisecond
	m = update(t, m, tea.WindowSizeMsg{Width: 80, Height: 24})
	m = update(t, m, stateMsg{st: st})
	m.health.local = doctorRun{checks: []doctor.Check{{Name: "config", Status: doctor.OK}}, done: true}
	m.health.cluster = doctorRun{done: true}
	m.cron, m.cronEntries = cronOn, []string{cronTestLine}
	m.tkHint, m.tkHintKnown = hint{}, true
	m.lastSync = &apply.Summary{At: m.now().Add(-2 * time.Hour), Changes: 3}
	for _, tw := range tweaks {
		tw(&m)
	}
	m.invalidate()
	return update(t, m, tea.WindowSizeMsg{Width: 80, Height: 24})
}

// homeSetups are Home and the welcome in the states the frame and theme
// tests draw: every step, the quiet line, the welcome.
var homeSetups = []struct {
	name  string
	setup func(t *testing.T) Model
}{
	{"home steps", func(t *testing.T) Model {
		d, st := cleanHome(t)
		st.CLIs["k9s"] = plan.CLIState{Available: []version.V{mustV(t, "0.50.6")}}
		cs := st.CLIs["kubectl"]
		cs.Available = append(cs.Available, mustV(t, "1.34.3"))
		st.CLIs["kubectl"] = cs
		return homeAt(t, d, st, func(m *Model) {
			m.draft.CLIs["k9s"] = config.Policy{Kind: config.TrackLatest}
			m.cron = cronOff
			m.tkHint = hint{copies: 12}
			m.health.local.checks = []doctor.Check{{Name: "path-bin", Status: doctor.FAIL}}
			m.homeCursor = 2
		})
	}},
	{"home quiet", func(t *testing.T) Model { d, st := cleanHome(t); return homeAt(t, d, st) }},
	{"home checking", func(t *testing.T) Model {
		d, st := cleanHome(t)
		return homeAt(t, d, st, func(m *Model) { m.st, m.health.local = nil, doctorRun{loading: true} })
	}},
	{"welcome", func(t *testing.T) Model {
		return welcomeModel(t, []string{"cli:helm", "cli:kubectl", "krew:neat", "helm-repo:a", "helm-plugin:diff"}, 80, 24)
	}},
	{"welcome empty", func(t *testing.T) Model { return welcomeModel(t, nil, 80, 24) }},
}

func stepKinds(m Model) []stepKind {
	var out []stepKind
	for _, s := range m.homeSteps() {
		out = append(out, s.kind)
	}
	return out
}

func TestTabOrderAndLanding(t *testing.T) {
	want := []string{"Home", "CLIs", "Krew plugins", "Helm repos", "Helm plugins", "Health"}
	if !slices.Equal(tabNames, want) || numTabs != 6 || tabHome != 0 || tabHealth != 5 {
		t.Fatalf("tabs %v numTabs %d", tabNames, numTabs)
	}
	d, st := cleanHome(t)
	if m := homeAt(t, d, st); m.tab != tabHome || m.mode != modeBrowse {
		t.Fatalf("landing tab %d mode %v, want Home", m.tab, m.mode)
	}
	d.FirstRun = true
	m := homeAt(t, d, st)
	if m.mode != modeWelcome {
		t.Fatalf("first run mode %v, want the welcome", m.mode)
	}
	if m = press(t, m, "x"); m.mode != modeBrowse || m.tab != tabCLIs {
		t.Fatalf("after the welcome: mode %v tab %d, want CLIs", m.mode, m.tab)
	}
	// The help names six tabs.
	if v := plain(view(press(t, m, "?"))); !strings.Contains(v, "tab 1-6") {
		t.Fatalf("help:\n%s", v)
	}
}

func TestHomeStepsDerivation(t *testing.T) {
	// Each source alone, on the clean model.
	pendingCLI := func(m *Model) { m.draft.CLIs["k9s"] = config.Policy{Kind: config.TrackLatest} }
	k9s := func(st *plan.State) {
		st.CLIs["k9s"] = plan.CLIState{Available: []version.V{mustV(t, "0.50.6")}}
	}
	errCLI := func(st *plan.State) {
		cs := st.CLIs["kubectl"]
		cs.Err = errors.New("checksum mismatch")
		st.CLIs["kubectl"] = cs
	}
	update134 := func(st *plan.State) {
		cs := st.CLIs["kubectl"]
		cs.Available = []version.V{mustV(t, "1.34.2"), mustV(t, "1.34.3")}
		st.CLIs["kubectl"] = cs
	}
	copies := func(m *Model) { m.tkHint = hint{copies: 2} }
	warn := func(m *Model) {
		m.health.local.checks = []doctor.Check{{Name: "path-bin", Status: doctor.FAIL, Detail: "not on PATH"}}
	}
	cronOffT := func(m *Model) { m.cron, m.cronEntries = cronOff, nil }
	for _, c := range []struct {
		name   string
		st     func(*plan.State)
		tweaks []func(*Model)
		first  bool
		want   []stepKind
	}{
		{"clean", nil, nil, false, nil},
		{"pending", k9s, []func(*Model){pendingCLI}, false, []stepKind{stepApply}},
		{"errors", errCLI, nil, false, []stepKind{stepErrors}},
		{"updates", update134, nil, false, []stepKind{stepUpdates}},
		{"copies", nil, []func(*Model){copies}, false, []stepKind{stepTakeover}},
		{"health", nil, []func(*Model){warn}, false, []stepKind{stepHealth}},
		{"cron", nil, []func(*Model){cronOffT}, false, []stepKind{stepCron}},
		{"first run", nil, nil, true, []stepKind{stepApply, stepFirstRun}},
		// No cron step until a config is saved: a sync without one exits 2.
		{"first run, cron off", nil, []func(*Model){cronOffT}, true, []stepKind{stepApply, stepFirstRun}},
		{"cron off, nothing saved", nil, []func(*Model){cronOffT, func(m *Model) { m.saved = &config.Config{Version: 1} }}, false,
			[]stepKind{stepApply}},
		{"all, capped at five", func(st *plan.State) { k9s(st); errCLI(st) },
			[]func(*Model){pendingCLI, copies, warn, cronOffT}, true,
			[]stepKind{stepApply, stepErrors, stepTakeover, stepHealth, stepFirstRun}},
		{"all saved, capped at five", func(st *plan.State) {
			update134(st)
			st.CLIs["k9s"] = plan.CLIState{Err: errors.New("checksum mismatch")}
		}, []func(*Model){pendingCLI, copies, warn, cronOffT}, false,
			[]stepKind{stepApply, stepErrors, stepUpdates, stepTakeover, stepHealth}},
		{"updates before copies", func(st *plan.State) { update134(st) },
			[]func(*Model){copies, cronOffT}, false,
			[]stepKind{stepUpdates, stepTakeover, stepCron}},
	} {
		t.Run(c.name, func(t *testing.T) {
			d, st := cleanHome(t)
			d.FirstRun = c.first
			if c.st != nil {
				c.st(&st)
			}
			m := homeAt(t, d, st, c.tweaks...)
			if got := stepKinds(m); !slices.Equal(got, c.want) {
				t.Fatalf("steps %v, want %v\n%s", got, c.want, plain(view(m)))
			}
			if len(m.homeSteps()) > maxSteps {
				t.Fatalf("%d steps", len(m.homeSteps()))
			}
		})
	}
}

// "Everything is in place." only when it is true.
func TestEverythingInPlaceOnlyWhenTrue(t *testing.T) {
	const all = "Everything is in place."
	for _, c := range []struct {
		name  string
		tweak func(*Model)
		want  string
	}{
		{"clean", func(*Model) {}, all},
		{"cluster unchecked", func(m *Model) { m.health.cluster = doctorRun{} },
			"Local checks passed. Cluster checks have not run (open Health)."},
		{"cluster running", func(m *Model) { m.health.cluster = doctorRun{loading: true} },
			"Local checks passed. Cluster checks are running."},
		{"local loading", func(m *Model) { m.health.local = doctorRun{loading: true} }, "Checking…"},
		{"versions loading", func(m *Model) { m.st = nil }, "Checking…"},
		{"takeover not known", func(m *Model) { m.tkHintKnown = false }, "Checking…"},
		{"no doctor", func(m *Model) { m.d.Doctor = nil }, "Health checks are not available here"},
	} {
		t.Run(c.name, func(t *testing.T) {
			d, st := cleanHome(t)
			m := homeAt(t, d, st, c.tweak)
			v := flat(plain(view(m)))
			if !strings.Contains(v, c.want) {
				t.Fatalf("want %q:\n%s", c.want, plain(view(m)))
			}
			if c.want != all && strings.Contains(v, all) {
				t.Fatalf("claims everything is in place:\n%s", plain(view(m)))
			}
		})
	}
	// Never beside a step, an error or a failed run.
	for name, tweak := range map[string]func(*Model){
		"local error":   func(m *Model) { m.health.local = doctorRun{err: errors.New("boom")} },
		"cluster error": func(m *Model) { m.health.cluster = doctorRun{err: errors.New("unreachable")} },
		"dirty":         func(m *Model) { delete(m.draft.CLIs, "kubectl"); m.unticked[itemKey{kindCLI, "kubectl"}] = true },
		"copies":        func(m *Model) { m.tkHint = hint{path: true} },
	} {
		d, st := cleanHome(t)
		m := homeAt(t, d, st, tweak)
		if v := flat(plain(view(m))); strings.Contains(v, all) || len(m.homeSteps()) == 0 {
			t.Fatalf("%s: steps %v:\n%s", name, stepKinds(m), plain(view(m)))
		}
	}
	// The last sync line comes with it.
	d, st := cleanHome(t)
	if v := plain(view(homeAt(t, d, st))); !strings.Contains(v, "last sync 2h ago") {
		t.Fatalf("no last sync line:\n%s", v)
	}
}

func TestHomeCards(t *testing.T) {
	card := func(m Model, title string) homeCard {
		t.Helper()
		for _, c := range m.homeCards() {
			if c.title == title {
				return c
			}
		}
		t.Fatalf("no %s card", title)
		return homeCard{}
	}
	d, st := cleanHome(t)
	m := homeAt(t, d, st)
	for _, c := range []struct{ title, value, detail string }{
		{"Tools", "1", "1 CLI"},
		{"Updates", "✓ 0", "all up to date"},
		{"Health", "✓ ok", "all checks pass"},
		{"Cron", "✓ on", "weekdays at 11:10"},
		{"Last sync", "2h ago", "3 changes"},
	} {
		if got := card(m, c.title); got.value != c.value || got.detail != c.detail {
			t.Errorf("clean %s: %q / %q, want %q / %q", c.title, got.value, got.detail, c.value, c.detail)
		}
	}
	for _, c := range []struct {
		name         string
		tweak        func(*Model)
		title, value string
		detail       string
	}{
		{"pending", func(m *Model) { delete(m.draft.CLIs, "kubectl"); m.unticked[itemKey{kindCLI, "kubectl"}] = true },
			"Tools", "0", "1 change not applied"},
		{"first run", func(m *Model) { m.d.FirstRun = true }, "Tools", "1", "not applied yet"},
		{"checking", func(m *Model) { m.st = nil }, "Updates", "…", "checking versions"},
		{"local loading", func(m *Model) { m.health.local = doctorRun{loading: true} }, "Health", "…", "running checks"},
		{"cluster unchecked", func(m *Model) { m.health.cluster = doctorRun{} }, "Health", "✓ local ok", "cluster not checked"},
		{"attention", func(m *Model) {
			m.health.local.checks = []doctor.Check{{Name: "a", Status: doctor.WARN}, {Name: "b", Status: doctor.FAIL}}
		}, "Health", "! 2", "need attention"},
		{"error", func(m *Model) { m.health.local = doctorRun{err: errors.New("x")} }, "Health", "! error", "checks did not run"},
		{"no doctor", func(m *Model) { m.d.Doctor = nil }, "Health", "n/a", "not available"},
		{"cron off", func(m *Model) { m.cron = cronOff }, "Cron", "○ off", "sync runs by hand"},
		{"cron unknown", func(m *Model) { m.cron = cronUnknown }, "Cron", "? unknown", "crontab unreadable"},
		{"cron absent", func(m *Model) { m.cron = cronAbsent }, "Cron", "n/a", "no crontab here"},
		{"never synced", func(m *Model) { m.lastSync = nil }, "Last sync", "never", "no sync yet"},
		{"sync failed", func(m *Model) { m.lastSync.Failures = 2 }, "Last sync", "! 2h ago", "2 failed"},
		{"sync unreadable", func(m *Model) { m.lastSync, m.lastSyncErr = nil, errors.New("bad json") }, "Last sync", "! unreadable", "summary unreadable"},
	} {
		d, st := cleanHome(t)
		m := homeAt(t, d, st, c.tweak)
		if got := card(m, c.title); got.value != c.value || got.detail != c.detail {
			t.Errorf("%s: %s %q / %q, want %q / %q", c.name, c.title, got.value, got.detail, c.value, c.detail)
		}
	}
	// Updates counted from the rows, with the key that moves pins.
	d, st = cleanHome(t)
	cs := st.CLIs["kubectl"]
	cs.Available = append(cs.Available, mustV(t, "1.34.3"))
	st.CLIs["kubectl"] = cs
	if got := card(homeAt(t, d, st), "Updates"); got.value != "↑ 1" || got.detail != "U, then s" {
		t.Errorf("update: %+v", got)
	}
}

// enter on a step goes where the step says and never applies by itself.
func TestHomeEnterTargets(t *testing.T) {
	enterOn := func(t *testing.T, m Model, k stepKind) Model {
		t.Helper()
		i := slices.Index(stepKinds(m), k)
		if i < 0 {
			t.Fatalf("no %v step in %v", k, stepKinds(m))
		}
		m.homeCursor = i
		return pressDrive(t, m, "enter")
	}
	t.Run("pending opens confirm", func(t *testing.T) {
		d, st := cleanHome(t)
		f := &fakes{doneAll: true}
		d = f.deps(d)
		st.CLIs["k9s"] = plan.CLIState{Available: []version.V{mustV(t, "0.50.6")}}
		m := homeAt(t, d, st, func(m *Model) { m.draft.CLIs["k9s"] = config.Policy{Kind: config.TrackLatest} })
		m = enterOn(t, m, stepApply)
		if m.mode != modeConfirm || len(f.order()) != 0 {
			t.Fatalf("mode %v calls %v", m.mode, f.order())
		}
		// n goes back to Home, still nothing done.
		if m = press(t, m, "n"); m.mode != modeBrowse || m.tab != tabHome || len(f.order()) != 0 {
			t.Fatalf("after n: mode %v tab %d calls %v", m.mode, m.tab, f.order())
		}
	})
	t.Run("errors jump to the row", func(t *testing.T) {
		d, st := cleanHome(t)
		cs := st.CLIs["kubectl"]
		cs.Err = errors.New("boom")
		st.CLIs["kubectl"] = cs
		m := enterOn(t, homeAt(t, d, st), stepErrors)
		if r, _ := m.currentRow(); m.tab != tabCLIs || r.name != "kubectl" {
			t.Fatalf("tab %d row %s", m.tab, r.name)
		}
	})
	t.Run("updates jump to the first update", func(t *testing.T) {
		d, st := cleanHome(t)
		cs := st.CLIs["kubectl"]
		cs.Available = append(cs.Available, mustV(t, "1.34.3"))
		st.CLIs["kubectl"] = cs
		m := homeAt(t, d, st)
		m.filter[tabCLIs] = "zzz" // a filter hiding the row is cleared
		m = enterOn(t, m, stepUpdates)
		if r, _ := m.currentRow(); m.tab != tabCLIs || r.name != "kubectl" || m.filter[tabCLIs] != "" {
			t.Fatalf("tab %d row %s filter %q", m.tab, r.name, m.filter[tabCLIs])
		}
	})
	t.Run("copies open the takeover screen", func(t *testing.T) {
		d, st := cleanHome(t)
		calls := 0
		d.TakeoverPlan = func(context.Context) (takeover.Block, error) {
			calls++
			return takeover.Block{Text: "sudo rm /usr/bin/kubectl\n", Commands: "sudo rm /usr/bin/kubectl\n"}, nil
		}
		m := enterOn(t, homeAt(t, d, st, func(m *Model) { m.tkHint = hint{copies: 1} }), stepTakeover)
		if m.mode != modeTakeover || calls != 1 {
			t.Fatalf("mode %v calls %d", m.mode, calls)
		}
		if m = press(t, m, "esc"); m.mode != modeBrowse || m.tab != tabHome {
			t.Fatalf("esc: mode %v tab %d", m.mode, m.tab)
		}
	})
	t.Run("health jumps to the first check to look at", func(t *testing.T) {
		d, st := cleanHome(t)
		m := homeAt(t, d, st, func(m *Model) {
			m.health.local.checks = []doctor.Check{
				{Name: "config", Status: doctor.OK}, {Name: "path-bin", Status: doctor.WARN, Detail: "x"},
			}
		})
		m = enterOn(t, m, stepHealth)
		if r, _ := m.currentRow(); m.tab != tabHealth || r.name != "path-bin" {
			t.Fatalf("tab %d row %s", m.tab, r.name)
		}
	})
	t.Run("cron jumps to the cron row", func(t *testing.T) {
		d, st := cleanHome(t)
		m := homeAt(t, d, st, func(m *Model) {
			m.cron = cronOff
			m.health.local.checks = []doctor.Check{{Name: "config", Status: doctor.OK}}
		})
		m.cursor[tabHealth] = 1
		m = enterOn(t, m, stepCron)
		if r, _ := m.currentRow(); m.tab != tabHealth || r.key.kind != kindCron || m.mode != modeBrowse {
			t.Fatalf("tab %d row %s mode %v", m.tab, r.name, m.mode)
		}
	})
	t.Run("first run goes to CLIs", func(t *testing.T) {
		d, st := cleanHome(t)
		d.FirstRun = true
		m := press(t, homeAt(t, d, st), "x", fmt.Sprint(tabHome+1)) // past the welcome, then Home
		m = enterOn(t, m, stepFirstRun)
		if m.tab != tabCLIs || m.mode != modeBrowse {
			t.Fatalf("tab %d mode %v", m.tab, m.mode)
		}
	})
}

// Home reads what is known: it never asks the cluster and never probes
// the owners of old copies by itself.
func TestHomeAsksNothing(t *testing.T) {
	d, st := cleanHome(t)
	var mu sync.Mutex
	var scopes []doctor.Scope
	d.Doctor = func(_ context.Context, s doctor.Scope) ([]doctor.Check, error) {
		mu.Lock()
		defer mu.Unlock()
		scopes = append(scopes, s)
		return []doctor.Check{{Name: "config", Status: doctor.OK}}, nil
	}
	probes, hints := 0, 0
	d.TakeoverPlan = func(context.Context) (takeover.Block, error) { probes++; return takeover.Block{Text: "x"}, nil }
	d.Takeover = func(context.Context) (int, bool) { hints++; return 1, false }
	d.Observe = func(context.Context, *config.Config) plan.State { return st }
	d.Catalog = testCatalog(t)
	m := New(d)
	m.healthDelay = time.Millisecond
	m = update(t, m, tea.WindowSizeMsg{Width: 120, Height: 30})
	m = drive(t, m, m.Init())
	for _, k := range []string{"j", "k", "down", "up", "G", "g", "r"} {
		m = pressDrive(t, m, k)
		_ = view(m)
	}
	m = drive(t, m, tea.Tick(5*time.Millisecond, func(time.Time) tea.Msg { return nil }))
	mu.Lock()
	defer mu.Unlock()
	if slices.Contains(scopes, doctor.Cluster) || probes != 0 {
		t.Fatalf("scopes %v probes %d", scopes, probes)
	}
	if hints == 0 || !m.tkHintKnown || m.tkHint.copies != 1 || m.tab != tabHome {
		t.Fatalf("takeover hint not loaded at start: %d calls, %+v, tab %d", hints, m.tkHint, m.tab)
	}
	if !slices.Contains(stepKinds(m), stepTakeover) {
		t.Fatalf("steps %v", stepKinds(m))
	}
}

// On Home the row keys do nothing; the key bar says what works.
func TestHomeKeys(t *testing.T) {
	d, st := cleanHome(t)
	st.CLIs["k9s"] = plan.CLIState{Available: []version.V{mustV(t, "0.50.6")}}
	cs := st.CLIs["kubectl"]
	cs.Available = append(cs.Available, mustV(t, "1.34.3"))
	st.CLIs["kubectl"] = cs
	m := homeAt(t, d, st, func(m *Model) { m.cron = cronOff })
	before := cloneConfig(m.draft)
	for _, k := range []string{"space", "a", "p", "u", "U", "A", "N", "/", "i", "v", "x"} {
		mm := press(t, m, k)
		if mm.mode != modeBrowse || mm.tab != tabHome || !configEqual(mm.draft, before) || len(mm.undo) != 0 {
			t.Fatalf("%s on Home: mode %v tab %d draft %+v", k, mm.mode, mm.tab, mm.draft.CLIs)
		}
	}
	bar := plain(keyBar(m))
	for _, want := range []string{"enter", "j/k", "r recheck", "? help"} {
		if !strings.Contains(bar, want) {
			t.Fatalf("key bar %q lacks %q", bar, want)
		}
	}
	if bar := plain(keyBar(resize(t, m, 120, 30))); !strings.Contains(bar, "q quit") {
		t.Fatalf("key bar at 120 %q lacks q", bar)
	}
	for _, not := range []string{"space", "filter", "policy"} {
		if strings.Contains(bar, not) {
			t.Fatalf("key bar %q offers %q", bar, not)
		}
	}
	// j/k move over the steps; the selected one is marked.
	n := len(m.homeSteps())
	if n < 2 {
		t.Fatalf("steps %v", stepKinds(m))
	}
	m = press(t, m, "j")
	if m.homeCursor != 1 {
		t.Fatalf("j: cursor %d", m.homeCursor)
	}
	m = press(t, m, "G", "j")
	if m.homeCursor != n-1 {
		t.Fatalf("G j: cursor %d of %d", m.homeCursor, n)
	}
	if l := rowLine(plain(view(m)), m.homeSteps()[n-1].text); !strings.Contains(l, "▌") {
		t.Fatalf("selected step not marked: %q", l)
	}
	// Tab keys and s work as elsewhere.
	if mm := press(t, m, fmt.Sprint(tabCLIs+1)); mm.tab != tabCLIs {
		t.Fatalf("CLIs key: tab %d", mm.tab)
	}
	if mm := press(t, m, "s"); mm.mode != modeBrowse || mm.status != "nothing to apply" {
		t.Fatalf("s with nothing to apply: mode %v status %q", mm.mode, mm.status)
	}
	m.draft.CLIs["k9s"] = config.Policy{Kind: config.TrackLatest}
	m.invalidate()
	if mm := press(t, m, "s"); mm.mode != modeConfirm {
		t.Fatalf("s: mode %v", mm.mode)
	}
}

func configEqual(a, b *config.Config) bool {
	return fmt.Sprint(cloneConfig(a)) == fmt.Sprint(cloneConfig(b))
}

// A click on a step selects it; a click on the selected step acts.
func TestHomeMouse(t *testing.T) {
	d, st := cleanHome(t)
	m := homeAt(t, d, st, func(m *Model) {
		m.cron = cronOff
		m.tkHint = hint{copies: 1}
	})
	for _, size := range [][2]int{{80, 24}, {150, 40}, {60, 15}, {330, 80}} {
		mm := resize(t, m, size[0], size[1])
		steps := mm.homeSteps()
		last := steps[len(steps)-1]
		prefix := []rune(last.text)
		y := lineIndex(plain(view(mm)), string(prefix[:min(20, len(prefix))]))
		if y < 0 {
			t.Fatalf("%v: step not drawn:\n%s", size, plain(view(mm)))
		}
		x := mm.layout().x + 6
		mm = update(t, mm, click(x, y))
		if mm.homeCursor != len(steps)-1 || mm.tab != tabHome {
			t.Fatalf("%v: click selected %d tab %d", size, mm.homeCursor, mm.tab)
		}
		mm = update(t, mm, click(x, y))
		if mm.tab != tabHealth {
			t.Fatalf("%v: second click: tab %d, want Health (cron)", size, mm.tab)
		}
	}
}

// Home fits every size in every theme; at 60x15 the cards fold into one
// summary so the steps stay visible.
func TestHomeFits(t *testing.T) {
	d, st := cleanHome(t)
	st.CLIs["k9s"] = plan.CLIState{Available: []version.V{mustV(t, "0.50.6")}}
	m := homeAt(t, d, st, func(m *Model) {
		m.draft.CLIs["k9s"] = config.Policy{Kind: config.TrackLatest}
		m.cron = cronOff
		m.tkHint = hint{copies: 3}
		m.health.local.checks = []doctor.Check{{Name: "path-bin", Status: doctor.FAIL}}
	})
	for _, th := range Themes {
		for _, size := range [][2]int{{60, 15}, {80, 24}, {120, 30}, {150, 40}, {200, 50}, {330, 80}} {
			mm := withTheme(resize(t, m, size[0], size[1]), th)
			lines := mm.screenLines()
			if len(lines) != size[1] {
				t.Fatalf("%s %v: %d lines", th, size, len(lines))
			}
			for _, l := range lines {
				if w := lipgloss.Width(l); w > size[0] {
					t.Fatalf("%s %v: width %d: %q", th, size, w, plain(l))
				}
			}
			v := plain(strings.Join(lines, "\n"))
			for _, s := range mm.homeSteps() {
				if !strings.Contains(v, s.text[:min(20, len(s.text))]) {
					t.Fatalf("%s %v: step %q not shown:\n%s", th, size, s.text, v)
				}
			}
			if size == [2]int{60, 15} && !strings.Contains(v, "Tools 2 · Updates 0") {
				t.Fatalf("%s 60x15: no compact summary:\n%s", th, v)
			}
			if size[0] >= 150 && !slices.ContainsFunc(lines, func(l string) bool { return strings.Count(l, "╭") == 5 }) {
				t.Fatalf("%s %v: cards not in one row:\n%s", th, size, v)
			}
		}
	}
}

// Every step's badge is enter, the key that goes to the exact place;
// pending changes show s, which does the same there.
func TestHomeStepBadges(t *testing.T) {
	m := homeSetups[0].setup(t)
	if len(m.homeSteps()) < 5 {
		t.Fatalf("steps %v", stepKinds(m))
	}
	for _, s := range m.homeSteps() {
		want := "enter"
		if s.kind == stepApply {
			want = "s"
		}
		if s.key != want {
			t.Fatalf("%v: badge %q, want %q", s.kind, s.key, want)
		}
	}
}

// A tool that could not be checked (a failed release lookup or install
// probe) is never "all up to date", and never "Everything is in place.".
func TestHomeLookupFailed(t *testing.T) {
	d, st := cleanHome(t)
	probe := st
	probe.CLIs = map[string]plan.CLIState{"kubectl": {Err: errors.New("probe failed")}}
	if c := homeAt(t, d, probe).updatesCard(); c.value != "? unknown" || c.detail != "some tools could not be checked" {
		t.Fatalf("updates card after a failed probe %+v", c)
	}
	cs := st.CLIs["kubectl"]
	cs.Available, cs.AvailableErr = nil, errors.New("rate limited")
	st.CLIs["kubectl"] = cs
	m := homeAt(t, d, st)
	for _, c := range m.homeCards() {
		if c.title == "Updates" && (c.value != "? unknown" || c.detail != "some tools could not be checked") {
			t.Fatalf("updates card %+v", c)
		}
	}
	if v := flat(plain(view(m))); strings.Contains(v, "Everything is in place.") || !strings.Contains(v, "Some tools could not be checked (see the CLIs tab).") {
		t.Fatalf("lookup failure hidden:\n%s", plain(view(m)))
	}
}

// A failed last sync or an unreadable crontab is said, not hidden behind
// "Everything is in place.".
func TestHomeQuietNamesProblems(t *testing.T) {
	for _, c := range []struct {
		name  string
		tweak func(*Model)
		want  string
	}{
		{"sync failed", func(m *Model) { m.lastSync.Failures = 2 }, "Last sync had 2 failures (see Health)."},
		{"sync unreadable", func(m *Model) { m.lastSync, m.lastSyncErr = nil, errors.New("bad") },
			"The last sync summary could not be read (see Health)."},
		{"cron unknown", func(m *Model) { m.cron = cronUnknown }, "The crontab could not be read; r reads it again."},
	} {
		d, st := cleanHome(t)
		m := homeAt(t, d, st, c.tweak)
		v := flat(plain(view(m)))
		if strings.Contains(v, "Everything is in place.") || !strings.Contains(v, c.want) {
			t.Fatalf("%s: want %q:\n%s", c.name, c.want, plain(view(m)))
		}
	}
}

// A click arms the step it selected; a second click acts only on that
// same step: a key, a tab click or a change of the steps disarms it.
func TestHomeClickArming(t *testing.T) {
	d, st := cleanHome(t)
	m := homeAt(t, d, st, func(m *Model) { m.cron = cronOff })
	stepXY := func(m Model, k stepKind) (int, int) {
		t.Helper()
		for _, s := range m.homeSteps() {
			if s.kind == k {
				return m.layout().x + 6, lineIndex(plain(view(m)), s.text)
			}
		}
		t.Fatalf("no %v step", k)
		return 0, 0
	}
	x, y := stepXY(m, stepCron)
	armed := update(t, m, click(x, y))
	if !armed.homeArmed {
		t.Fatal("click did not arm")
	}
	// A key in between: the next click only selects again.
	if mm := update(t, press(t, armed, "k"), click(x, y)); mm.tab != tabHome {
		t.Fatalf("acted after a key: tab %d", mm.tab)
	}
	// A click on a tab disarms (and switches).
	l := armed.layout()
	tb := l.tabs[tabCLIs]
	if mm := update(t, armed, click(l.x+tb.x+1, tb.y)); mm.homeArmed || mm.tab != tabCLIs {
		t.Fatalf("tab click: armed %v tab %d", mm.homeArmed, mm.tab)
	}
	// The steps change between the clicks: a new step takes the line; the
	// second click must not act on it.
	changed := update(t, armed, takeoverHintMsg{seq: armed.tkHintSeq, h: hint{copies: 1}})
	if changed.homeArmed {
		t.Fatal("still armed after the steps changed")
	}
	if mm := update(t, changed, click(x, y)); mm.mode != modeBrowse || mm.tab != tabHome {
		t.Fatalf("acted on a different step: mode %v tab %d", mm.mode, mm.tab)
	}
	// Untouched, the second click acts.
	if mm := update(t, armed, click(x, y)); mm.tab != tabHealth {
		t.Fatalf("second click: tab %d", mm.tab)
	}
}

// The wheel moves the step selection on Home.
func TestHomeWheel(t *testing.T) {
	m := homeSetups[0].setup(t)
	m.homeCursor = 0
	m = update(t, m, tea.MouseWheelMsg{Button: tea.MouseWheelDown})
	if m.homeCursor != 1 {
		t.Fatalf("wheel down: %d", m.homeCursor)
	}
	m = update(t, m, tea.MouseWheelMsg{Button: tea.MouseWheelUp})
	m = update(t, m, tea.MouseWheelMsg{Button: tea.MouseWheelUp})
	if m.homeCursor != 0 {
		t.Fatalf("wheel up: %d", m.homeCursor)
	}
}

// The steps are computed once per update on Home and reused by the view.
func TestHomeStepsCached(t *testing.T) {
	m := homeSetups[0].setup(t)
	if !m.stepsOK || !slices.Equal(stepKinds(m), kindsOf(m.computeSteps())) {
		t.Fatalf("steps not cached: ok %v", m.stepsOK)
	}
	m = update(t, m, takeoverHintMsg{seq: m.tkHintSeq, h: hint{}})
	if !m.stepsOK || slices.Contains(stepKinds(m), stepTakeover) {
		t.Fatalf("stale cached steps: %v", stepKinds(m))
	}
	m.invalidate()
	if m.stepsOK {
		t.Fatal("invalidate kept the steps")
	}
}

func kindsOf(steps []homeStep) []stepKind {
	var out []stepKind
	for _, s := range steps {
		out = append(out, s.kind)
	}
	return out
}

// A slow hint from the start can't overwrite a fresher one; an apply that
// failed asks again instead of keeping the old hint.
func TestTakeoverHintSequence(t *testing.T) {
	d, st := cleanHome(t)
	calls := 0
	d.Takeover = func(context.Context) (int, bool) { calls++; return 4, false }
	m := homeAt(t, d, st)
	m = update(t, m, applyDoneMsg{res: apply.Result{}, takeover: hint{copies: 1}})
	if m.tkHint.copies != 1 {
		t.Fatalf("hint after apply %+v", m.tkHint)
	}
	m = update(t, m, takeoverHintMsg{seq: 0, h: hint{copies: 9}}) // the old Find answers late
	if m.tkHint.copies != 1 {
		t.Fatalf("stale hint applied: %+v", m.tkHint)
	}
	calls = 0
	nm, cmd := m.Update(applyDoneMsg{err: errors.New("setup failed")})
	m = drive(t, nm.(Model), cmd)
	if calls != 1 || m.tkHint.copies != 4 {
		t.Fatalf("after a failed apply: %d calls, hint %+v", calls, m.tkHint)
	}
}
