package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/Andr0id88/kgear/internal/apply"
	"github.com/Andr0id88/kgear/internal/doctor"
	"github.com/Andr0id88/kgear/internal/krew"
)

// welcomeModel is a first run at w x h before anything was observed: the
// welcome waits for nothing.
func welcomeModel(t *testing.T, adopted []string, w, h int) Model {
	t.Helper()
	d, _ := kubectlInstalled(t)
	d.FirstRun, d.Adopted, d.Catalog = true, adopted, testCatalog(t)
	return update(t, New(d), tea.WindowSizeMsg{Width: w, Height: h})
}

func TestWelcomeOnlyOnFirstRun(t *testing.T) {
	m := welcomeModel(t, []string{"cli:kubectl"}, 80, 24)
	if m.mode != modeWelcome || m.st != nil {
		t.Fatalf("mode %v, state %v: the welcome should show at once", m.mode, m.st)
	}
	v := flat(plain(view(m)))
	for _, want := range []string{
		"kgear",
		"Your Kubernetes gear: install, pin, switch and keep current, from one TUI.",
		"Found on this machine", "1 CLI",
		"1. Review what is ticked.",
		"2. Press s to apply; nothing changes until you confirm.",
		"3. Old copies stay untouched; kgear shows you how to remove them.",
		"tick", "versions", "help",
		"press any key to continue",
	} {
		if !strings.Contains(v, want) {
			t.Fatalf("welcome lacks %q:\n%s", want, plain(view(m)))
		}
	}
	d, st := kubectlInstalled(t)
	if m := newTestModel(t, d, st); m.mode == modeWelcome || strings.Contains(plain(view(m)), "press any key to continue") {
		t.Fatalf("welcome with a config:\n%s", plain(view(m)))
	}
}

func TestWelcomeCounts(t *testing.T) {
	for _, c := range []struct {
		adopted []string
		want    string
	}{
		{[]string{"cli:helm", "cli:kubectl", "krew:neat", "helm-repo:a", "helm-repo:b"}, "2 CLIs, 1 krew plugin and 2 helm repos"},
		{[]string{"cli:helm", "krew:a", "krew:b", "helm-repo:a", "helm-plugin:diff"}, "1 CLI, 2 krew plugins, 1 helm repo and 1 helm plugin"},
		{nil, "nothing yet, a starter set is ticked"},
	} {
		v := flat(plain(view(welcomeModel(t, c.adopted, 120, 30))))
		if !strings.Contains(v, c.want) {
			t.Fatalf("%v: want %q in\n%s", c.adopted, c.want, v)
		}
	}
}

// Any key, or a click, continues to the CLIs tab; q and ctrl+c quit.
func TestWelcomeAnyKeyContinues(t *testing.T) {
	for _, k := range []string{"enter", "space", "esc", "x", "s", "1", "?", "tab", "down"} {
		m := press(t, welcomeModel(t, nil, 80, 24), k)
		if m.mode != modeBrowse || m.tab != tabCLIs {
			t.Fatalf("%s: mode %v tab %d", k, m.mode, m.tab)
		}
		if len(m.undo) != 0 || m.status != "" {
			t.Fatalf("%s acted beyond continuing: undo %d status %q", k, len(m.undo), m.status)
		}
	}
	m := update(t, welcomeModel(t, nil, 80, 24), click(40, 10))
	if m.mode != modeBrowse || m.tab != tabCLIs {
		t.Fatalf("click: mode %v tab %d", m.mode, m.tab)
	}
	for _, k := range []string{"q", "ctrl+c"} {
		if _, cmd := welcomeModel(t, nil, 80, 24).Update(key(k)); !isQuit(cmd) {
			t.Fatalf("%s did not quit", k)
		}
	}
}

// After the welcome a dim reminder stays on the CLIs tab until the first
// save; the welcome itself never returns.
func TestFirstRunReminder(t *testing.T) {
	d, st := kubectlInstalled(t)
	d.FirstRun = true
	d.Adopted = []string{"cli:kubectl"}
	f := &fakes{}
	d = f.deps(d)
	m := newTestModel(t, d, st)
	const rem = "First run: nothing is saved yet"
	if v := plain(view(m)); m.tab != tabCLIs || !strings.Contains(v, rem) {
		t.Fatalf("no reminder on CLIs:\n%s", v)
	}
	if v := plain(view(press(t, m, fmt.Sprint(tabRepos+1)))); strings.Contains(v, rem) {
		t.Fatalf("reminder on another tab:\n%s", v)
	}
	m = pressDrive(t, m, "w")
	if v := plain(view(m)); strings.Contains(v, rem) || m.mode == modeWelcome {
		t.Fatalf("after w: mode %v\n%s", m.mode, v)
	}
	// That the next start (with the saved config) has no welcome is
	// tested in cmd: TestFirstRunOnlyWithoutConfig.
}

// The welcome fits every size in every theme and always ends in the way
// out.
func TestWelcomeFits(t *testing.T) {
	adopted := []string{"cli:helm", "cli:kubectl", "krew:neat", "helm-repo:a", "helm-plugin:diff"}
	for _, th := range Themes {
		for _, size := range [][2]int{{60, 15}, {70, 16}, {80, 24}, {120, 30}, {150, 40}, {200, 50}, {330, 80}} {
			m := withTheme(welcomeModel(t, adopted, size[0], size[1]), th)
			lines := m.screenLines()
			what := fmt.Sprintf("%s %v", th, size)
			if len(lines) != size[1] {
				t.Fatalf("%s: %d lines", what, len(lines))
			}
			for _, l := range lines {
				if w := lipgloss.Width(l); w > size[0] {
					t.Fatalf("%s: width %d: %q", what, w, plain(l))
				}
			}
			v := plain(strings.Join(lines, "\n"))
			if !strings.Contains(v, "press any key to continue") || !strings.Contains(v, "kgear") {
				t.Fatalf("%s:\n%s", what, v)
			}
			if size[1] >= 24 && !strings.Contains(flat(v), "2. Press s to apply") {
				t.Fatalf("%s: steps cut:\n%s", what, v)
			}
		}
	}
}

// Everything that arrives while the welcome shows is applied, not lost.
func TestWelcomeKeepsLoading(t *testing.T) {
	_, st := kubectlInstalled(t)
	m := welcomeModel(t, []string{"cli:kubectl"}, 80, 24)
	m = update(t, m, stateMsg{seq: m.obsSeq, st: st})
	m = update(t, m, doctorMsg{seq: m.health.local.seq, checks: []doctor.Check{{Name: "config", Status: doctor.OK}}})
	m = update(t, m, cronMsg{lines: []string{cronTestLine}})
	m = update(t, m, krewIndexMsg{entries: []krew.IndexEntry{{Name: "neat"}}})
	m = update(t, m, takeoverHintMsg{seq: m.tkHintSeq, h: hint{copies: 2}})
	m = update(t, m, lastSyncMsg{sum: &apply.Summary{At: m.now()}})
	if m.mode != modeWelcome {
		t.Fatalf("a message left the welcome: mode %v", m.mode)
	}
	m = press(t, m, "enter")
	if m.st == nil || m.loading || !m.health.local.done || m.cron != cronOn || !m.krewIdxDone ||
		!m.tkHintKnown || m.tkHint.copies != 2 || m.lastSync == nil {
		t.Fatalf("lost while welcoming: st %v loading %v local %v cron %v idx %v hint %+v sync %v",
			m.st != nil, m.loading, m.health.local.done, m.cron, m.krewIdxDone, m.tkHint, m.lastSync)
	}
	if r, ok := m.currentRow(); !ok || m.tab != tabCLIs || r.name == "" {
		t.Fatalf("no rows on CLIs after the welcome")
	}
}

// The key hints are for the screen after the welcome, and say so.
func TestWelcomeHintsLabelled(t *testing.T) {
	v := flat(plain(view(welcomeModel(t, nil, 80, 24))))
	if !strings.Contains(v, "On the next screen:") {
		t.Fatalf("hints not labelled:\n%s", v)
	}
}
