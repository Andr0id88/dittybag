package tui

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/Andr0id88/dittybag/internal/catalog"
	"github.com/Andr0id88/dittybag/internal/config"
	"github.com/Andr0id88/dittybag/internal/plan"
	"github.com/Andr0id88/dittybag/internal/version"
)

// pressCmd presses k and returns the model and the command it started.
func pressCmd(t *testing.T, m Model, k string) (Model, tea.Cmd) {
	t.Helper()
	nm, cmd := m.Update(key(k))
	return nm.(Model), cmd
}

// clipboardText runs cmd (and any batch it holds) and returns the text of
// the clipboard command among them, or "" when there is none.
func clipboardText(t *testing.T, cmd tea.Cmd) string {
	t.Helper()
	queue := []tea.Cmd{cmd}
	for len(queue) > 0 {
		c := queue[0]
		queue = queue[1:]
		if c == nil {
			continue
		}
		msg := c()
		if b, ok := msg.(tea.BatchMsg); ok {
			queue = append(queue, b...)
			continue
		}
		if fmt.Sprintf("%T", msg) == fmt.Sprintf("%T", tea.SetClipboard("x")()) {
			return reflect.ValueOf(msg).String()
		}
	}
	return ""
}

// helmState: helm installed and active at 3.19.0 with newer minors and a
// new major released; k9s configured with no releases looked up.
func helmState(t *testing.T, pol config.Policy) (Deps, plan.State) {
	h := mustV(t, "3.19.0")
	var avail []version.V
	for _, s := range []string{"4.0.0", "3.21.0-rc.1", "3.20.1", "3.20.0", "3.19.2", "3.19.0"} {
		avail = append(avail, mustV(t, s))
	}
	cfg := &config.Config{Version: 1, CLIs: map[string]config.Policy{
		"helm": pol,
		"k9s":  {Kind: config.TrackLatest},
	}}
	st := plan.State{CLIs: map[string]plan.CLIState{
		"helm": {Installed: []version.V{h}, Active: &h, Available: avail},
		"k9s":  {},
	}, HaveHelm: true}
	return Deps{Config: cfg}, st
}

func TestUpdateKeyStaysInMajor(t *testing.T) {
	for _, c := range []struct {
		name   string
		pol    config.Policy
		want   config.Policy
		status string
	}{
		{"pin", pinned(t, "3.19.0"), pinned(t, "3.20.1"), "helm: 3.19.0 -> 3.20.1"},
		{"minor", config.Policy{Kind: config.TrackMinor, Major: 3, Minor: 19},
			config.Policy{Kind: config.TrackMinor, Major: 3, Minor: 20}, "helm: 3.19.x -> 3.20.x"},
		{"latest", config.Policy{Kind: config.TrackLatest}, config.Policy{Kind: config.TrackLatest}, "already tracks the latest"},
		{"newest pin", pinned(t, "3.20.1"), pinned(t, "3.20.1"), "newest in major 3"},
	} {
		d, st := helmState(t, c.pol)
		m := press(t, moveTo(t, newTestModel(t, d, st), "helm"), "u")
		if got := m.Draft().CLIs["helm"]; got != c.want {
			t.Errorf("%s: policy %+v, want %+v", c.name, got, c.want)
		}
		if !strings.Contains(m.status, c.status) {
			t.Errorf("%s: status %q, want %q", c.name, m.status, c.status)
		}
		if strings.Contains(m.status, "4.0.0 ->") || m.Draft().CLIs["helm"].Pin.Major == 4 {
			t.Errorf("%s: crossed a major: %q", c.name, m.status)
		}
	}
	// Releases not looked up yet: nothing changes.
	d, st := helmState(t, pinned(t, "3.19.0"))
	m := press(t, moveTo(t, newTestModel(t, d, st), "k9s"), "u")
	if m.Draft().CLIs["k9s"] != (config.Policy{Kind: config.TrackLatest}) || !strings.Contains(m.status, "versions not checked yet") {
		t.Fatalf("k9s: %+v %q", m.Draft().CLIs["k9s"], m.status)
	}
	// u only edits the selection; nothing is saved or installed.
	f := &fakes{}
	d, st = helmState(t, pinned(t, "3.19.0"))
	m = pressDrive(t, moveTo(t, newTestModel(t, f.deps(d), st), "helm"), "u")
	if len(f.order()) != 0 || m.mode != modeBrowse {
		t.Fatalf("u ran %v", f.order())
	}
}

func TestUpdateAllSummary(t *testing.T) {
	d, st := helmState(t, pinned(t, "3.19.0"))
	s0, s1 := mustV(t, "1.31.0"), mustV(t, "1.32.2")
	d.Config.CLIs["stern"] = config.Policy{Kind: config.TrackMinor, Major: 1, Minor: 31}
	st.CLIs["stern"] = plan.CLIState{Installed: []version.V{s0}, Active: &s0, Available: []version.V{s1, s0, mustV(t, "2.0.0")}}
	m := press(t, newTestModel(t, d, st), "U")
	if m.Draft().CLIs["helm"] != pinned(t, "3.20.1") ||
		m.Draft().CLIs["stern"] != (config.Policy{Kind: config.TrackMinor, Major: 1, Minor: 32}) {
		t.Fatalf("draft %+v", m.Draft().CLIs)
	}
	for _, want := range []string{"updated 2 CLIs", "helm 3.19.0 -> 3.20.1", "stern 1.31.x -> 1.32.x", "1 not checked yet"} {
		if !strings.Contains(m.status, want) {
			t.Fatalf("status %q missing %q", m.status, want)
		}
	}
	// One undo step takes both back.
	m = press(t, m, "ctrl+z")
	if m.Draft().CLIs["helm"] != pinned(t, "3.19.0") || m.Draft().CLIs["stern"].Minor != 31 {
		t.Fatalf("undo U: %+v", m.Draft().CLIs)
	}
	// Nothing left to move.
	d, st = helmState(t, config.Policy{Kind: config.TrackLatest})
	if m := press(t, newTestModel(t, d, st), "U"); !strings.Contains(m.status, "nothing to update") {
		t.Fatalf("status %q", m.status)
	}
}

// selection is what undo restores.
type selection struct {
	draft    *config.Config
	unticked map[itemKey]bool
	stash    stash
}

func selOf(m Model) selection {
	u := map[itemKey]bool{}
	for k, v := range m.unticked {
		u[k] = v
	}
	return selection{cloneConfig(m.draft), u, cloneStash(m.stash)}
}

func TestUndoRedoRoundTrip(t *testing.T) {
	d, st := kubectlInstalled(t)
	m := newTestModel(t, d, st)
	if m = press(t, m, "ctrl+z"); !strings.Contains(m.status, "nothing to undo") {
		t.Fatalf("empty undo: %q", m.status)
	}
	s0 := selOf(m)
	m = press(t, moveTo(t, m, "kubectl"), "space") // removal
	s1 := selOf(m)
	m = press(t, moveTo(t, m, "argocd"), "space")
	s2 := selOf(m)
	m = moveTo(t, m, "stern")

	m = press(t, m, "ctrl+z")
	if !reflect.DeepEqual(selOf(m), s1) || !strings.Contains(m.status, "undid") {
		t.Fatalf("undo 1: %q", m.status)
	}
	if r, _ := m.currentRow(); r.name != "argocd" {
		t.Fatalf("undo left the cursor on %s, want argocd", r.name)
	}
	m = press(t, m, "ctrl+z")
	if !reflect.DeepEqual(selOf(m), s0) || len(m.Removals().CLIs) != 0 {
		t.Fatalf("undo 2: removals %v", m.Removals())
	}
	if r, _ := m.currentRow(); r.name != "kubectl" {
		t.Fatalf("undo left the cursor on %s, want kubectl", r.name)
	}
	m = press(t, m, "ctrl+y", "ctrl+y")
	if !reflect.DeepEqual(selOf(m), s2) || !strings.Contains(m.status, "redid") {
		t.Fatalf("redo: %q", m.status)
	}
	if m = press(t, m, "ctrl+y"); !strings.Contains(m.status, "nothing to redo") {
		t.Fatalf("empty redo: %q", m.status)
	}
	// A new change drops the redo steps.
	m = press(t, m, "ctrl+z", "G", "space")
	if m = press(t, m, "ctrl+y"); !strings.Contains(m.status, "nothing to redo") {
		t.Fatalf("redo after a new change: %q", m.status)
	}
	// Capped at 50 steps.
	m = newTestModel(t, d, st)
	m = moveTo(t, m, "argocd")
	for range 60 {
		m = press(t, m, "space")
	}
	if len(m.undo) != maxUndo {
		t.Fatalf("undo stack %d, want %d", len(m.undo), maxUndo)
	}
}

// Undo is cleared by a successful apply.
func TestUndoClearedByApply(t *testing.T) {
	d, st := removalState(t)
	f := &fakes{doneAll: true}
	m := press(t, moveTo(t, newTestModel(t, f.deps(d), st), "k9s"), "space", "s")
	m = pressDrive(t, m, "y")
	m = pressDrive(t, m, "enter")
	if len(m.undo)+len(m.redo) != 0 {
		t.Fatalf("undo %d redo %d after apply", len(m.undo), len(m.redo))
	}
}

func TestSaveKey(t *testing.T) {
	d, st := kubectlInstalled(t)
	f := &fakes{}
	m := newTestModel(t, f.deps(d), st)
	if m = pressDrive(t, m, "w"); !strings.Contains(m.status, "nothing to save") || len(f.order()) != 0 {
		t.Fatalf("clean w: %q %v", m.status, f.order())
	}
	m = press(t, moveTo(t, m, "kubectl"), "space") // installed: removal
	m = press(t, moveTo(t, m, "k9s"), "space")     // not installed
	m = pressDrive(t, m, "w")
	if got := f.order(); !reflect.DeepEqual(got, []string{"save"}) {
		t.Fatalf("calls %v, want only save", got)
	}
	if _, ok := f.saved.CLIs["kubectl"]; ok || len(f.saved.CLIs) != 0 {
		t.Fatalf("saved %+v", f.saved.CLIs)
	}
	if m.dirty() || len(m.undo) != 0 {
		t.Fatalf("dirty %v undo %d after w", m.dirty(), len(m.undo))
	}
	if !reflect.DeepEqual(m.Removals().CLIs, []string{"kubectl"}) || !strings.Contains(m.status, "saved; 1 removal still needs s") {
		t.Fatalf("removals %v status %q", m.Removals(), m.status)
	}
	// q asks: the removal is saved but not applied.
	if qm, cmd := pressCmd(t, m, "q"); cmd != nil || !strings.Contains(view(qm), "1 removal has not been applied. Quit anyway? [y/N]") {
		t.Fatalf("q after w with a pending removal:\n%s", view(qm))
	}
	// Nothing pending: the plain message.
	d, st = kubectlInstalled(t)
	f = &fakes{}
	m = pressDrive(t, press(t, moveTo(t, newTestModel(t, f.deps(d), st), "argocd"), "space"), "w")
	if m.status != "selection saved, nothing installed" {
		t.Fatalf("status %q", m.status)
	}
	// A failed save says why and keeps the changes.
	d, st = kubectlInstalled(t)
	f = &fakes{saveFn: func() error { return errors.New("disk full") }}
	m = pressDrive(t, press(t, moveTo(t, newTestModel(t, f.deps(d), st), "argocd"), "space"), "w")
	if !m.dirty() || !strings.Contains(m.status, "disk full") || m.tone != toneErr {
		t.Fatalf("failed save: dirty %v status %q", m.dirty(), m.status)
	}
}

func TestCopyKey(t *testing.T) {
	d, st := kubectlInstalled(t)
	d.BinDirAbs = "/home/u/.local/bin"
	d.Config.Helm.Repos = map[string]string{"jetstack": "https://charts.jetstack.io"}
	d.Config.Krew.Plugins = []string{"neat"}
	st.HaveHelm, st.KrewPresent = true, true
	st.CLIs["k9s"] = plan.CLIState{System: &plan.SystemCopy{Path: "/usr/bin/k9s"}}
	m := newTestModel(t, d, st)
	for _, c := range []struct {
		tab  int
		row  string
		want string
	}{
		{tabCLIs, "kubectl", "/home/u/.local/bin/kubectl"},
		{tabCLIs, "k9s", "/usr/bin/k9s"},
		{tabCLIs, "argocd", "argocd"},
		{tabKrew, "neat", "neat"},
		{tabRepos, "jetstack", "https://charts.jetstack.io"},
	} {
		mm := m
		mm.tab = c.tab
		mm, cmd := pressCmd(t, moveTo(t, mm, c.row), "c")
		if got := clipboardText(t, cmd); got != c.want {
			t.Errorf("%s: copied %q, want %q", c.row, got, c.want)
		}
		if !strings.Contains(mm.status, "copied "+c.want) {
			t.Errorf("%s: status %q", c.row, mm.status)
		}
	}
	// A long text is cut on the status line, never wider than the window.
	d.BinDirAbs = "/" + strings.Repeat("very-long-directory/", 10)
	mm, _ := pressCmd(t, moveTo(t, newTestModel(t, d, st), "kubectl"), "c")
	if v := plain(view(mm)); !strings.Contains(v, "copied /very-long") {
		t.Fatalf("long copy:\n%s", v)
	}
}

func TestOpenKey(t *testing.T) {
	d, st := kubectlInstalled(t)
	d.Config.Helm.Repos = map[string]string{"jetstack": "https://charts.jetstack.io"}
	d.Config.Krew.Plugins = []string{"neat"}
	st.HaveHelm, st.KrewPresent = true, true
	var opened []string
	d.Open = func(_ context.Context, u string) error { opened = append(opened, u); return nil }
	m := newTestModel(t, d, st)
	for _, c := range []struct {
		tab  int
		row  string
		want string
	}{
		{tabCLIs, "kubectl", "https://kubernetes.io/docs/reference/kubectl/"},
		{tabKrew, "neat", "https://krew.sigs.k8s.io/plugins/"},
		{tabRepos, "jetstack", "https://charts.jetstack.io"},
	} {
		mm := m
		mm.tab = c.tab
		opened = nil
		mm = pressDrive(t, moveTo(t, mm, c.row), "o")
		if !reflect.DeepEqual(opened, []string{c.want}) || !strings.Contains(mm.status, "opened "+c.want) {
			t.Errorf("%s: opened %v status %q", c.row, opened, mm.status)
		}
	}
	// No opener, a failing one, or one that hangs: the URL is shown and copied.
	old := openTimeout
	openTimeout = 50 * time.Millisecond
	t.Cleanup(func() { openTimeout = old })
	hung := make(chan struct{})
	t.Cleanup(func() { close(hung) })
	for name, open := range map[string]func(context.Context, string) error{
		"none":  nil,
		"fails": func(context.Context, string) error { return errors.New("no display") },
		"hangs": func(context.Context, string) error { <-hung; return nil }, // until the test ends
	} {
		d.Open = open
		m := moveTo(t, newTestModel(t, d, st), "kubectl")
		nm, cmd := m.Update(key("o"))
		m = nm.(Model)
		start := time.Now()
		msg := cmd()
		if time.Since(start) > 5*time.Second {
			t.Fatalf("%s: open blocked %v", name, time.Since(start))
		}
		nm, cmd = m.Update(msg)
		m = nm.(Model)
		u := "https://kubernetes.io/docs/reference/kubectl/"
		if got := clipboardText(t, cmd); got != u || !strings.Contains(m.status, u) {
			t.Errorf("%s: copied %q status %q", name, got, m.status)
		}
	}
}

func TestToolURL(t *testing.T) {
	if got := toolURL(catalog.Tool{Homepage: "https://a.example"}); got != "https://a.example" {
		t.Fatal(got)
	}
	if got := toolURL(catalog.Tool{Repo: "o/r"}); got != "https://github.com/o/r/releases" {
		t.Fatal(got)
	}
}

func TestSelectAllNoneRespectFilter(t *testing.T) {
	d, st := kubectlInstalled(t)
	m := typeText(t, press(t, newTestModel(t, d, st), "/"), "kubec")
	m = press(t, m, "enter")
	visible := map[string]bool{}
	for _, r := range m.visibleRows() {
		visible[r.name] = true
	}
	if !visible["kubectl"] || visible["k9s"] || len(visible) < 3 {
		t.Fatalf("filter rows %v", visible)
	}
	m = press(t, m, "A")
	for n := range visible {
		if _, ok := m.Draft().CLIs[n]; !ok {
			t.Fatalf("A left %s unticked", n)
		}
	}
	if _, ok := m.Draft().CLIs["argocd"]; ok {
		t.Fatal("A ticked a filtered-out row")
	}
	if !strings.Contains(m.status, fmt.Sprintf("ticked %d rows", len(visible)-1)) {
		t.Fatalf("A status %q", m.status)
	}
	m = press(t, m, "N")
	for n := range visible {
		if _, ok := m.Draft().CLIs[n]; ok {
			t.Fatalf("N left %s ticked", n)
		}
	}
	if _, ok := m.Draft().CLIs["k9s"]; !ok {
		t.Fatal("N unticked a filtered-out row")
	}
	if want := fmt.Sprintf("unticked %d rows, 1 marked for removal; ctrl+z undoes", len(visible)); m.status != want {
		t.Fatalf("N status %q, want %q", m.status, want)
	}
	if !reflect.DeepEqual(m.Removals().CLIs, []string{"kubectl"}) {
		t.Fatalf("removals %v", m.Removals())
	}
	m = press(t, m, "ctrl+z", "ctrl+z")
	if !reflect.DeepEqual(m.Draft().CLIs, d.Config.CLIs) || len(m.Removals().CLIs) != 0 {
		t.Fatalf("undo A, N: %+v", m.Draft().CLIs)
	}
}

func TestNumberKeysFollowTabCount(t *testing.T) {
	d, st := kubectlInstalled(t)
	m := newTestModel(t, d, st)
	for i := numTabs; i >= 1; i-- {
		if m = press(t, m, fmt.Sprint(i)); m.tab != i-1 {
			t.Fatalf("%d: tab %d", i, m.tab)
		}
	}
	if m = press(t, m, fmt.Sprint(numTabs+1)); m.tab != 0 {
		t.Fatalf("%d switched to tab %d", numTabs+1, m.tab)
	}
}

func click(x, y int) tea.MouseClickMsg {
	return tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft}
}

// screenPos finds the row's line and the column of its name on screen.
func screenPos(t *testing.T, m Model, name string) (x, y int) {
	t.Helper()
	for i, l := range strings.Split(plain(view(m)), "\n") {
		r := []rune(l)
		for _, mark := range []string{"● ", "○ ", "✗ "} {
			s := mark + name
			if j := strings.Index(l, s); j >= 0 {
				next := len([]rune(l[:j+len(s)]))
				if next == len(r) || r[next] == ' ' || r[next] == '*' {
					return len([]rune(l[:j])) + 2, i
				}
			}
		}
	}
	t.Fatalf("row %s not on screen:\n%s", name, plain(view(m)))
	return 0, 0
}

func TestMouse(t *testing.T) {
	for _, size := range [][2]int{{80, 24}, {120, 30}, {60, 15}, {330, 80}} {
		d, st := systemState(t)
		m := resize(t, newTestModel(t, d, st), size[0], size[1])
		// Wheel moves three rows.
		c := m.cursor[m.tab]
		if m = update(t, m, tea.MouseWheelMsg{Button: tea.MouseWheelDown, X: 5, Y: 5}); m.cursor[m.tab] != c+3 {
			t.Fatalf("%v: wheel down: cursor %d", size, m.cursor[m.tab])
		}
		if m = update(t, m, tea.MouseWheelMsg{Button: tea.MouseWheelUp, X: 5, Y: 5}); m.cursor[m.tab] != c {
			t.Fatalf("%v: wheel up: cursor %d", size, m.cursor[m.tab])
		}
		// A click on the name selects the row without ticking it.
		x, y := screenPos(t, m, "k9s")
		m = update(t, m, click(x+1, y))
		if r, _ := m.currentRow(); r.name != "k9s" || r.ticked {
			t.Fatalf("%v: click on k9s selected %s ticked %v", size, r.name, r.ticked)
		}
		// A click on the marker toggles it.
		x, y = screenPos(t, m, "stern")
		m = update(t, m, click(x-2, y))
		if r, _ := m.currentRow(); r.name != "stern" || r.ticked {
			t.Fatalf("%v: marker click on stern: %s ticked %v", size, r.name, r.ticked)
		}
		if m = press(t, m, "ctrl+z"); !m.inDraft(itemKey{kindCLI, "stern"}) {
			t.Fatalf("%v: marker click not undoable", size)
		}
		// A section header, the message line and the key bar do nothing.
		before := m
		hy := lineIndex(plain(view(m)), "MANAGED")
		for _, yy := range []int{hy, size[1] - 1, size[1] - 2} {
			if m = update(t, m, click(3, yy)); m.cursor != before.cursor || m.tab != before.tab {
				t.Fatalf("%v: click at y %d moved the cursor", size, yy)
			}
		}
		// A click on a tab switches to it, where the label is drawn.
		lines := strings.Split(plain(view(m)), "\n")
		for _, label := range []string{"Repos", "Helm repos"} {
			if i := strings.Index(lines[1], label); i >= 0 {
				m = update(t, m, click(len([]rune(lines[1][:i]))+1, 1))
				break
			}
		}
		if m.tab != tabRepos {
			t.Fatalf("%v: tab click: tab %d\n%s", size, m.tab, lines[1])
		}
		// Clicks do nothing outside browse.
		m = press(t, m, "?")
		if m = update(t, m, click(3, 1)); m.mode != modeHelp || m.tab != tabRepos {
			t.Fatalf("%v: click in help: mode %v tab %d", size, m.mode, m.tab)
		}
	}
}

func TestMouseModeFromDeps(t *testing.T) {
	d, st := kubectlInstalled(t)
	if v := newTestModel(t, d, st).View(); v.MouseMode != tea.MouseModeNone {
		t.Fatalf("mouse off: %v", v.MouseMode)
	}
	d.Mouse = true
	if v := newTestModel(t, d, st).View(); v.MouseMode != tea.MouseModeCellMotion {
		t.Fatalf("mouse on: %v", v.MouseMode)
	}
}

func TestKeyBarUpdateAndUndo(t *testing.T) {
	d, st := helmState(t, pinned(t, "3.19.0"))
	m := moveTo(t, newTestModel(t, d, st), "helm")
	if bar := keyBar(m); !strings.Contains(bar, "u update") || strings.Contains(bar, "ctrl+z") {
		t.Fatalf("pinned helm bar %q", bar)
	}
	d, st = helmState(t, config.Policy{Kind: config.TrackLatest})
	m = moveTo(t, newTestModel(t, d, st), "helm")
	if bar := keyBar(m); strings.Contains(bar, "u update") {
		t.Fatalf("latest helm bar %q", bar)
	}
	m = press(t, m, "p")
	if bar := keyBar(m); !strings.Contains(bar, "ctrl+z undo") {
		t.Fatalf("after a change %q", bar)
	}
}

func TestHelpListsNewKeys(t *testing.T) {
	d, st := kubectlInstalled(t)
	m := press(t, newTestModel(t, d, st), "?")
	if m.helpScrolls() {
		t.Fatalf("help scrolls at 80x24:\n%s", plain(view(m)))
	}
	v := plain(view(m))
	for _, want := range []string{"ctrl+z", "ctrl+y", "A N", "u U", "enter v", " o ", " c ", " w ", "mouse", " T "} {
		if !strings.Contains(v, want) {
			t.Fatalf("help missing %q:\n%s", want, v)
		}
	}
}

// Pinned rows say what is newer in their major (the TUI's Observe looks
// pinned tools up too); apply never moves a pin, so the header does not
// count it as an update.
func TestPinnedStatuses(t *testing.T) {
	d, st := helmState(t, pinned(t, "3.19.0"))
	m := newTestModel(t, d, st)
	if c := rowCells(t, m, "helm")[2]; c.text != "pinned · 3.20.1 available" || c.tone != toneWarn || c.mark != markUpdate {
		t.Fatalf("newer in major: %q tone %v", c.text, c.tone)
	}
	if v := plain(view(m)); strings.Contains(strings.Split(v, "\n")[0], "update") {
		t.Fatalf("pin counted as an update: %q", strings.Split(v, "\n")[0])
	}
	hs := st.CLIs["helm"]
	hs.Available = []version.V{mustV(t, "4.0.0"), mustV(t, "3.19.0")}
	st.CLIs["helm"] = hs
	if c := rowCells(t, newTestModel(t, d, st), "helm")[2]; c.text != "pinned" || c.tone != toneOK || c.mark != markOK {
		t.Fatalf("newest in major: %q tone %v", c.text, c.tone)
	}
	hs.Available, hs.AvailableErr = nil, errors.New("rate limited")
	st.CLIs["helm"] = hs
	m = newTestModel(t, d, st)
	if c := rowCells(t, m, "helm")[2]; c.text != "pinned · versions could not be checked" || c.tone != toneDim {
		t.Fatalf("lookup failed: %q tone %v", c.text, c.tone)
	}
	if m = press(t, moveTo(t, m, "helm"), "u"); !strings.Contains(m.status, "versions could not be checked") {
		t.Fatalf("u: %q", m.status)
	}
	for _, e := range plan.Build(m.draft, *m.st, plan.Apply, m.Removals()).Errors {
		if strings.Contains(e.Error(), "helm") {
			t.Fatalf("lookup failure blocks apply: %v", e)
		}
	}
}

// s waits for a w that is still writing.
func TestApplyWaitsForSave(t *testing.T) {
	d, st := kubectlInstalled(t)
	f := &fakes{}
	m := press(t, moveTo(t, newTestModel(t, f.deps(d), st), "k9s"), "space")
	m, _ = pressCmd(t, m, "w")
	if m = press(t, m, "s"); m.mode != modeBrowse || m.status != "still saving, try again" {
		t.Fatalf("s during w: mode %v status %q", m.mode, m.status)
	}
}

// With cron on, w says the next sync installs what was saved.
func TestSaveMentionsCron(t *testing.T) {
	for _, on := range []bool{true, false} {
		d, st := kubectlInstalled(t)
		f := &fakes{}
		m := newTestModel(t, f.deps(d), st)
		var lines []string
		if on {
			lines = []string{"10 11 * * 1-5 /opt/dittybag sync # dittybag"}
		}
		m = update(t, m, cronMsg{lines: lines})
		m = pressDrive(t, press(t, moveTo(t, m, "argocd"), "space"), "w")
		want := "selection saved, nothing installed"
		if on {
			want += "; the next sync installs it"
		}
		if m.status != want {
			t.Fatalf("cron %v: status %q, want %q", on, m.status, want)
		}
	}
}

// Changes made while w is writing stay undoable; only the steps that
// existed when w was pressed are dropped.
func TestUndoAfterSaveKeepsLaterSteps(t *testing.T) {
	d, st := kubectlInstalled(t)
	f := &fakes{}
	m := press(t, moveTo(t, newTestModel(t, f.deps(d), st), "argocd"), "space")
	m, cmd := pressCmd(t, m, "w")
	m = press(t, moveTo(t, m, "stern"), "space")
	m = update(t, m, cmd())
	if len(m.undo) != 1 || m.undo[0].label != "tick stern" {
		t.Fatalf("undo after w: %+v", m.undo)
	}
	if m = press(t, m, "ctrl+z"); m.inDraft(itemKey{kindCLI, "stern"}) || !m.inDraft(itemKey{kindCLI, "argocd"}) {
		t.Fatalf("undo of the later step: %+v", m.Draft().CLIs)
	}
}

// Clicks outside the rows, in the details pane or on the first-run banner,
// do nothing; a click after scrolling selects the row drawn there.
func TestMouseEdges(t *testing.T) {
	d, st := systemState(t) // first run: a banner above the table
	m := resize(t, newTestModel(t, d, st), 120, 30)
	l := m.layout()
	if l.details.w == 0 || len(l.banner) == 0 {
		t.Fatalf("layout %+v", l)
	}
	before := m.cursor
	for _, c := range [][2]int{
		{l.details.x + 3, l.rows.y + 1},
		{l.details.x + 3, l.body.y},
		{l.list.x + 5, l.body.y},     // banner
		{l.list.x + 2, l.body.y + 1}, // banner, at the marker column
	} {
		if m = update(t, m, click(c[0], c[1])); m.cursor != before || !reflect.DeepEqual(selOf(m), selOf(newTestModel(t, d, st))) {
			t.Fatalf("click at %v changed the screen", c)
		}
	}
	// Scroll to the end at 80x24, then click the row drawn near the bottom.
	m = press(t, resize(t, newTestModel(t, d, st), 80, 24), "G")
	if m.offset[m.tab] == 0 {
		t.Fatal("no scrolling at 80x24")
	}
	x, y := screenPos(t, m, "kyverno")
	if m = update(t, m, click(x, y)); func() string { r, _ := m.currentRow(); return r.name }() != "kyverno" {
		t.Fatal("click after scroll missed kyverno")
	}
	x, y = screenPos(t, m, "kind")
	m = update(t, m, click(x, y))
	if r, _ := m.currentRow(); r.name != "kind" || m.offset[m.tab] == 0 {
		t.Fatalf("click after scroll selected %s offset %d", r.name, m.offset[m.tab])
	}
}
