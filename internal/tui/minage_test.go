package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/Andr0id88/kgear/internal/config"
	"github.com/Andr0id88/kgear/internal/plan"
	"github.com/Andr0id88/kgear/internal/version"
)

// talosMinAge is talosctl tracking latest at 1.11.2 with 1.11.3 a day
// old and minAge 3d.
func talosMinAge(t *testing.T) (Deps, plan.State) {
	d, st := talosDated(t)
	d.Config.MinAge = config.Age(72 * time.Hour)
	cs := st.CLIs["talosctl"]
	a := mustV(t, "1.11.2")
	cs.Installed, cs.Active = []version.V{a}, &a
	cs.Released[mustV(t, "1.11.3")] = daysAgo(1)
	st.CLIs["talosctl"] = cs
	return d, st
}

func TestStatusSaysSyncWaits(t *testing.T) {
	d, st := talosMinAge(t)
	m := atTestNow(resize(t, newTestModel(t, d, st), 150, 40))
	m.invalidate()
	m.cacheRows()
	if l := rowLine(plain(view(m)), "talosctl"); !strings.Contains(l, "1.11.3 available · sync waits 2 days") {
		t.Fatalf("row %q", l)
	}
	v := paneText(moveTo(t, m, "talosctl"))
	if !strings.Contains(v, "minAge sync waits 3 days for new releases (1.11.3: 2 more days)") {
		t.Fatalf("pane:\n%s", v)
	}
	// Manual apply does not wait: the plan installs 1.11.3 now.
	m = press(t, moveTo(t, m, "talosctl"), "s")
	found := false
	for _, a := range m.run.plan.Actions {
		if a.Name == "talosctl" && a.To == "1.11.3" {
			found = true
		}
	}
	if !found {
		t.Fatalf("manual apply held back: %+v", m.run.plan.Actions)
	}
}

// Old enough, or minAge off: the status is as before.
func TestStatusWithoutWait(t *testing.T) {
	d, st := talosMinAge(t)
	d.Config.MinAge = 0
	m := atTestNow(resize(t, newTestModel(t, d, st), 150, 40))
	if l := rowLine(plain(view(m)), "talosctl"); strings.Contains(l, "waits") {
		t.Fatalf("row %q", l)
	}
	if v := paneText(moveTo(t, m, "talosctl")); strings.Contains(v, "minAge") {
		t.Fatalf("pane:\n%s", v)
	}
	d, st = talosMinAge(t)
	st.CLIs["talosctl"].Released[mustV(t, "1.11.3")] = daysAgo(5)
	m = atTestNow(resize(t, newTestModel(t, d, st), 150, 40))
	m.invalidate()
	m.cacheRows()
	if l := rowLine(plain(view(m)), "talosctl"); strings.Contains(l, "waits") {
		t.Fatalf("row %q", l)
	}
	if v := paneText(moveTo(t, m, "talosctl")); !strings.Contains(v, "minAge sync waits 3 days for new releases") || strings.Contains(v, "more day") {
		t.Fatalf("pane:\n%s", v)
	}
}

func TestCronCardSaysMinAge(t *testing.T) {
	d, st := talosMinAge(t)
	m := newTestModel(t, d, st)
	m.cron = cronOn
	if c := m.cronCard(); !strings.Contains(c.detail, "waits 3d for new releases") {
		t.Fatalf("card %+v", c)
	}
	d.Config.MinAge = 0
	m = newTestModel(t, d, st)
	m.cron = cronOn
	if c := m.cronCard(); strings.Contains(c.detail, "waits") {
		t.Fatalf("card %+v", c)
	}
}

// Not installed and every matching release still young: apply installs
// it now, sync would wait.
func TestStatusNotInstalledYoung(t *testing.T) {
	d, st := talosMinAge(t)
	cs := st.CLIs["talosctl"]
	cs.Installed, cs.Active = nil, nil
	cs.Available = []version.V{mustV(t, "1.11.3")}
	st.CLIs["talosctl"] = cs
	m := atTestNow(resize(t, newTestModel(t, d, st), 150, 40))
	m.invalidate()
	m.cacheRows()
	if l := rowLine(plain(view(m)), "talosctl"); !strings.Contains(l, "→ 1.11.3 on apply · sync waits 2 days") {
		t.Fatalf("row %q", l)
	}
	// An older release old enough: sync installs that, no wait to tell.
	cs.Available = []version.V{mustV(t, "1.11.3"), mustV(t, "1.11.2")}
	st.CLIs["talosctl"] = cs
	m = atTestNow(resize(t, newTestModel(t, d, st), 150, 40))
	m.invalidate()
	m.cacheRows()
	if l := rowLine(plain(view(m)), "talosctl"); strings.Contains(l, "waits") || !strings.Contains(l, "will install 1.11.3") {
		t.Fatalf("row %q", l)
	}
}
