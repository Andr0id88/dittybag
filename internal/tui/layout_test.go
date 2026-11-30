package tui

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"reflect"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/Andr0id88/kgear/internal/apply"
	"github.com/Andr0id88/kgear/internal/config"
	"github.com/Andr0id88/kgear/internal/doctor"
	"github.com/Andr0id88/kgear/internal/krew"
	"github.com/Andr0id88/kgear/internal/plan"
	"github.com/Andr0id88/kgear/internal/version"
)

// flat is the plain view as one line of words, without the panel's side
// borders, so text wrapped inside the panel reads as written.
func flat(v string) string {
	return strings.Join(strings.Fields(strings.ReplaceAll(plain(v), "│", " ")), " ")
}

// lineIndex is the index of the first plain view line containing s, or -1.
func lineIndex(v, s string) int {
	for i, l := range strings.Split(v, "\n") {
		if strings.Contains(l, s) {
			return i
		}
	}
	return -1
}

// rowLine is the plain view line of the named row: the name followed by a
// space or the changed mark.
func rowLine(v, name string) string {
	for _, l := range strings.Split(v, "\n") {
		for _, mark := range []string{"●", "○", "✗"} {
			if strings.Contains(l, mark+" "+name+" ") || strings.Contains(l, mark+" "+name+"*") {
				return l
			}
		}
	}
	return ""
}

func resize(t *testing.T, m Model, w, h int) Model {
	t.Helper()
	return update(t, m, tea.WindowSizeMsg{Width: w, Height: h})
}

func TestCLISections(t *testing.T) {
	d, st := systemState(t)
	d.FirstRun = false
	m := newTestModel(t, d, st)
	v := plain(view(m))
	order := []string{"MANAGED", " helm ", " stern ", "ON THIS SYSTEM", " k9s ", "AVAILABLE", " argocd "}
	last := -1
	for _, s := range order {
		i := lineIndex(v, s)
		if i < 0 || i <= last {
			t.Fatalf("order %v broken at %q (line %d, previous %d):\n%s", order, s, i, last, v)
		}
		last = i
	}
	// Headers are not rows: the cursor walks from stern straight to k9s.
	for _, r := range m.visibleRows() {
		if r.name == "" {
			t.Fatalf("a section header is selectable: %+v", r)
		}
	}
	m = press(t, moveTo(t, m, "stern"), "down")
	if r, _ := m.currentRow(); r.name != "k9s" {
		t.Fatalf("down from stern landed on %q, want k9s", r.name)
	}
	m = press(t, m, "g")
	if r, _ := m.currentRow(); r.name != "helm" {
		t.Fatalf("g landed on %q, want helm", r.name)
	}
	// Ticking a row never moves it under the cursor.
	m = moveTo(t, m, "argocd")
	before := m.cursor[m.tab]
	m = press(t, m, "space")
	if r, _ := m.currentRow(); r.name != "argocd" || m.cursor[m.tab] != before {
		t.Fatalf("ticking moved the cursor to %q", r.name)
	}
}

func TestFilterHidesEmptySections(t *testing.T) {
	d, st := systemState(t)
	d.FirstRun = false
	m := press(t, newTestModel(t, d, st), "/")
	m = typeText(t, m, "k9s")
	m = press(t, m, "enter")
	v := plain(view(m))
	if lineIndex(v, "ON THIS SYSTEM") < 0 || lineIndex(v, "MANAGED") >= 0 || lineIndex(v, "AVAILABLE") >= 0 {
		t.Fatalf("filter k9s:\n%s", v)
	}
	if !strings.Contains(v, "1 of 1") && !strings.Contains(v, `filter "k9s": 1`) {
		t.Fatalf("filter count missing:\n%s", v)
	}
}

func TestKrewSections(t *testing.T) {
	d, st := kubectlInstalled(t)
	d.Config.Krew.Plugins = []string{"neat"}
	st.KrewPresent = true
	st.KrewPlugins = map[string]string{"neat": "v2.0.4", "krew": "v0.4.5"}
	m := newTestModel(t, d, st)
	m = update(t, m, krewIndexMsg{entries: []krew.IndexEntry{{Name: "neat"}, {Name: "ctx"}, {Name: "tree"}}})
	v := plain(view(press(t, m, "tab")))
	order := []string{"INSTALLED", " neat ", "AVAILABLE", " ctx ", " tree "}
	last := -1
	for _, s := range order {
		i := lineIndex(v, s)
		if i < 0 || i <= last {
			t.Fatalf("order %v broken at %q:\n%s", order, s, v)
		}
		last = i
	}
	// Helm repos are one list without headers.
	d.Config.Helm.Repos = map[string]string{"a": "https://a.example"}
	v = plain(view(press(t, newTestModel(t, d, st), "tab", "tab")))
	if lineIndex(v, "MANAGED") >= 0 || lineIndex(v, "AVAILABLE") >= 0 || lineIndex(v, " a ") < 0 {
		t.Fatalf("repos tab:\n%s", v)
	}
}

func TestRowMarkers(t *testing.T) {
	d, st := kubectlInstalled(t)
	m := newTestModel(t, d, st)
	v := plain(view(m))
	if strings.Contains(v, "[x]") || strings.Contains(v, "[ ]") {
		t.Fatalf("old check boxes:\n%s", v)
	}
	if l := rowLine(v, "kubectl"); !strings.Contains(l, "●") || strings.Contains(l, "*") {
		t.Fatalf("ticked unchanged row: %q", l)
	}
	if l := rowLine(v, "argocd"); !strings.Contains(l, "○") {
		t.Fatalf("unticked row: %q", l)
	}
	// A changed row gets a mark; a pending removal an ✗ in the error tone.
	m = press(t, moveTo(t, m, "stern"), "space")
	m = press(t, moveTo(t, m, "kubectl"), "space")
	raw := view(m)
	v = plain(raw)
	if l := rowLine(v, "stern"); !strings.Contains(l, "● stern*") {
		t.Fatalf("ticked row without changed mark: %q", l)
	}
	if l := rowLine(v, "kubectl"); !strings.Contains(l, "✗ kubectl*") {
		t.Fatalf("pending removal: %q", l)
	}
	red := strings.TrimSuffix(strings.TrimPrefix(strings.SplitN(m.sty.err.Render("X"), "X", 2)[0], "\x1b["), "m")
	for _, l := range strings.Split(raw, "\n") {
		if strings.Contains(plain(l), "✗ kubectl") && !strings.Contains(l, red) {
			t.Fatalf("removal marker not red: %q", l)
		}
	}
}

// The selected row, and only it, carries the highlight background.
func TestSelectedRowHighlighted(t *testing.T) {
	d, st := kubectlInstalled(t)
	m := moveTo(t, newTestModel(t, d, st), "k9s")
	bg := m.sty.selected.GetBackground()
	if bg == nil {
		t.Fatal("no selection background")
	}
	code := strings.TrimPrefix(strings.SplitN(m.sty.selected.Render("X"), "X", 2)[0], "\x1b[")
	if code = strings.TrimSuffix(code, "m"); !strings.HasPrefix(code, "48;") {
		t.Fatalf("selection style has no background code: %q", code)
	}
	hits := 0
	for _, l := range strings.Split(view(m), "\n") {
		if strings.Contains(l, code) {
			hits++
			if !strings.Contains(plain(l), "▌") || !strings.Contains(plain(l), "k9s") {
				t.Fatalf("background on a line that is not the cursor row: %q", plain(l))
			}
		}
	}
	if hits != 1 {
		t.Fatalf("%d highlighted lines, want 1", hits)
	}
}

func TestDetailsPane(t *testing.T) {
	d, st := systemState(t)
	d.FirstRun = false
	m := moveTo(t, newTestModel(t, d, st), "helm")

	// 80 columns: no pane until i.
	if v := plain(view(m)); strings.Contains(v, "also on this system") || strings.Contains(v, "homepage") {
		t.Fatalf("details at 80 cols:\n%s", v)
	}
	o := press(t, m, "i")
	v := plain(view(o))
	for _, want := range []string{"helm", "3.19.x, patches only", "also on this system", "/usr/local/bin/helm", "homepage"} {
		if !strings.Contains(v, want) {
			t.Fatalf("details page missing %q:\n%s", want, v)
		}
	}
	// A page, not a box over the table: no rows behind it.
	if strings.Contains(v, "argocd") || strings.Contains(v, "MANAGED") || strings.Contains(v, "╭─ details") {
		t.Fatalf("details page shows the table:\n%s", v)
	}
	// j and k move to the next and previous row; the page follows.
	o = press(t, o, "j")
	if v := plain(view(o)); !strings.Contains(v, "1.31.x, patches only") || o.mode != modeDetails {
		t.Fatalf("j on the details page:\n%s", v)
	}
	o = press(t, o, "k")
	if v := plain(view(o)); !strings.Contains(v, "3.19.x, patches only") {
		t.Fatalf("k on the details page:\n%s", v)
	}
	if o = press(t, o, "esc"); strings.Contains(plain(view(o)), "homepage") || o.mode != modeBrowse {
		t.Fatalf("esc did not close the page:\n%s", plain(view(o)))
	}
	if r, _ := o.currentRow(); r.name != "helm" {
		t.Fatalf("cursor on %s after the page", r.name)
	}

	// 120 columns: the pane is always there and follows the cursor.
	w := resize(t, m, 120, 30)
	v = plain(view(w))
	for _, want := range []string{"3.19.x, patches only", "/usr/local/bin/helm", "homepage"} {
		if !strings.Contains(v, want) {
			t.Fatalf("pane missing %q:\n%s", want, v)
		}
	}
	w = moveTo(t, w, "stern")
	if v := plain(view(w)); !strings.Contains(v, "1.31.x, patches only") || !strings.Contains(v, "/usr/bin/stern") {
		t.Fatalf("pane did not follow the cursor:\n%s", v)
	}
}

func TestDetailsPolicyWords(t *testing.T) {
	for _, c := range []struct {
		pol  config.Policy
		want string
	}{
		{config.Policy{Kind: config.Pin, Pin: mustV(t, "1.12.3")}, "pinned to 1.12.3"},
		{config.Policy{Kind: config.TrackMinor, Major: 3, Minor: 19}, "3.19.x, patches only"},
		{config.Policy{Kind: config.TrackLatest}, "latest release"},
	} {
		if got := policyWords(c.pol); got != c.want {
			t.Errorf("%+v: %q, want %q", c.pol, got, c.want)
		}
	}
}

func TestDetailsOtherKinds(t *testing.T) {
	d, st := kubectlInstalled(t)
	d.Config.Krew.Plugins = []string{"neat"}
	d.Config.Helm.Repos = map[string]string{"jetstack": "https://charts.jetstack.io"}
	d.Config.Helm.Plugins = map[string]string{"diff": "https://github.com/databus23/helm-diff"}
	st.KrewPresent, st.HaveHelm = true, true
	st.KrewPlugins = map[string]string{"neat": "v2.0.4"}
	st.HelmPlugins = map[string]string{"diff": "3.9.0"}
	m := resize(t, newTestModel(t, d, st), 120, 30)
	m = update(t, m, krewIndexMsg{entries: []krew.IndexEntry{{Name: "neat", Description: "Remove clutter from manifests"}}})
	m = press(t, m, "tab")
	if v := plain(view(m)); !strings.Contains(v, "v2.0.4") || !strings.Contains(v, "Remove clutter") {
		t.Fatalf("krew details:\n%s", v)
	}
	m = press(t, m, "tab")
	if v := plain(view(m)); strings.Count(v, "https://charts.jetstack.io") < 2 {
		t.Fatalf("repo details:\n%s", v)
	}
	m = press(t, m, "tab")
	if v := plain(view(m)); strings.Count(v, "3.9.0") < 2 || strings.Count(v, "databus23") < 2 {
		t.Fatalf("plugin details:\n%s", v)
	}
}

func TestHeaderSummary(t *testing.T) {
	d, st := kubectlInstalled(t)
	d.Version = "v0.2.0"
	m := newTestModel(t, d, st)
	head := plain(strings.Split(view(m), "\n")[0])
	for _, want := range []string{"kgear v0.2.0", "2 in config · 1 to install · last sync never"} {
		if !strings.Contains(head, want) {
			t.Fatalf("header %q missing %q", head, want)
		}
	}
	if strings.Contains(head, "cron") {
		t.Fatalf("cron shown without CronStatus: %q", head)
	}
	// Updates count what apply would update.
	a, b := mustV(t, "0.50.5"), mustV(t, "0.50.6")
	st.CLIs["k9s"] = plan.CLIState{Installed: []version.V{a}, Active: &a, Available: []version.V{b, a}}
	if head := plain(strings.Split(view(newTestModel(t, d, st)), "\n")[0]); !strings.Contains(head, "2 in config · 1 update · last sync never") {
		t.Fatalf("header %q", head)
	}
}

func TestHeaderCron(t *testing.T) {
	for _, c := range []struct {
		name string
		on   bool
		err  error
		want string // "" means no cron part
	}{
		{"on", true, nil, "cron on"},
		{"off", false, nil, "cron off"},
		{"error", false, errors.New("crontab: permission denied"), "cron unknown"},
		{"no crontab", false, fmt.Errorf("run crontab: %w", exec.ErrNotFound), ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			d, st := kubectlInstalled(t)
			calls := 0
			d.CronStatus = func(context.Context) ([]string, error) {
				calls++
				if c.on {
					return []string{"10 11 * * 1-5 /opt/kgear sync # kgear"}, c.err
				}
				return nil, c.err
			}
			m := newTestModel(t, d, st)
			if head := plain(strings.Split(view(m), "\n")[0]); !strings.Contains(head, "cron unknown") {
				t.Fatalf("while loading: %q", head)
			}
			m = drive(t, m, m.Init())
			if calls != 1 {
				t.Fatalf("CronStatus called %d times", calls)
			}
			head := plain(strings.Split(view(m), "\n")[0])
			if c.want == "" {
				if strings.Contains(head, "cron") {
					t.Fatalf("header %q mentions cron", head)
				}
				return
			}
			if !strings.Contains(head, c.want) {
				t.Fatalf("header %q, want %q", head, c.want)
			}
		})
	}
}

// keyBar is the plain last line of the view with the badge padding
// folded: "space untick s apply ? help".
func keyBar(m Model) string {
	lines := strings.Split(plain(view(m)), "\n")
	return " " + strings.Join(strings.Fields(lines[len(lines)-1]), " ")
}

func TestKeyBarIsContextual(t *testing.T) {
	d, st := kubectlInstalled(t)
	m := newTestModel(t, d, st)
	ticked := keyBar(moveTo(t, m, "kubectl"))
	for _, want := range []string{"space untick", "enter versions", "p policy", "s apply", "? help"} {
		if !strings.Contains(ticked, want) {
			t.Fatalf("ticked CLI bar %q missing %q", ticked, want)
		}
	}
	if !strings.Contains(ticked, "i details") {
		t.Fatalf("narrow bar %q has no i details", ticked)
	}
	unticked := keyBar(moveTo(t, m, "argocd"))
	if !strings.Contains(unticked, "space tick") || strings.Contains(unticked, "p policy") {
		t.Fatalf("unticked CLI bar %q", unticked)
	}
	if wide := keyBar(resize(t, m, 120, 30)); strings.Contains(wide, "i details") {
		t.Fatalf("wide bar %q offers i although the pane is shown", wide)
	}
	repos := keyBar(press(t, m, "tab", "tab"))
	if !strings.Contains(repos, "a add") || strings.Contains(repos, "enter versions") || strings.Contains(repos, "p policy") {
		t.Fatalf("repos bar %q", repos)
	}
	// Narrow: truncated, help still there.
	narrow := keyBar(resize(t, moveTo(t, m, "kubectl"), 60, 15))
	if !strings.HasSuffix(strings.TrimRight(narrow, " "), "? help") || lipgloss.Width(narrow) > 60 {
		t.Fatalf("60 col bar %q", narrow)
	}
	// Nothing to apply and nothing changed: no apply key.
	d, st = kubectlInstalled(t)
	delete(d.Config.CLIs, "k9s")
	if bar := keyBar(newTestModel(t, d, st)); strings.Contains(bar, "s apply") {
		t.Fatalf("apply offered with nothing to apply: %q", bar)
	}
	// Other modes have their own keys.
	if bar := keyBar(press(t, moveTo(t, m, "kubectl"), "enter")); !strings.Contains(bar, "enter pin") {
		t.Fatalf("picker bar %q", bar)
	}
	if bar := keyBar(press(t, m, "?")); !strings.Contains(bar, "press any key to close") {
		t.Fatalf("help bar %q", bar)
	}
}

func TestHelpListsKeyGroups(t *testing.T) {
	d, st := kubectlInstalled(t)
	v := plain(view(press(t, newTestModel(t, d, st), "?")))
	for _, want := range []string{"Move", "Select", "View", "Apply", "space", "enter", "/", "i", "?"} {
		if !strings.Contains(v, want) {
			t.Fatalf("help missing %q:\n%s", want, v)
		}
	}
}

// startedRun ticks kubectl, applies, and has the run started without
// running Apply.
func startedRun(t *testing.T, m Model) Model {
	t.Helper()
	m = press(t, moveTo(t, m, "kubectl"), "space", "s", "y")
	m.runSeq++
	m.run.id, m.run.ch = m.runSeq, make(chan tea.Msg)
	return m
}

// modeSetups put a model into each screen.
var modeSetups = []struct {
	name  string
	setup func(t *testing.T, m Model) Model
}{
	{"browse", func(t *testing.T, m Model) Model { return m }},
	{"browse end", func(t *testing.T, m Model) Model { return press(t, m, "G") }},
	{"filter", func(t *testing.T, m Model) Model { return typeText(t, press(t, m, "/"), "k") }},
	{"help", func(t *testing.T, m Model) Model { return press(t, m, "?") }},
	{"details", func(t *testing.T, m Model) Model { return press(t, moveTo(t, m, "kubectl"), "i") }},
	{"picker", func(t *testing.T, m Model) Model { return press(t, moveTo(t, m, "kubectl"), "enter") }},
	{"add", func(t *testing.T, m Model) Model { return press(t, m, "tab", "tab", "a") }},
	{"quit", func(t *testing.T, m Model) Model { return press(t, moveTo(t, m, "argocd"), "space", "q") }},
	{"confirm", func(t *testing.T, m Model) Model { return press(t, moveTo(t, m, "kubectl"), "space", "s") }},
	{"applying", func(t *testing.T, m Model) Model {
		m = startedRun(t, m)
		return update(t, m, runEventMsg{id: m.run.id, e: apply.Event{Action: m.run.plan.Actions[0], Kind: apply.Finished}})
	}},
	{"applying downloading", func(t *testing.T, m Model) Model {
		m = startedRun(t, m)
		return update(t, m, applyFrameMsg{id: m.run.id, progress: []apply.Event{
			{Action: m.run.plan.Actions[0], Kind: apply.Progress, Done: 123_456_789, Total: 987_654_321},
		}})
	}},
	{"applying failed", func(t *testing.T, m Model) Model {
		m = startedRun(t, m)
		err := errors.New(strings.Repeat("checksum mismatch on a very long download URL ", 5))
		return update(t, m, runEventMsg{id: m.run.id, e: apply.Event{Action: m.run.plan.Actions[0], Kind: apply.Finished, Err: err}})
	}},
	{"applying cancelled", func(t *testing.T, m Model) Model {
		m = startedRun(t, m)
		m = update(t, m, applyFrameMsg{id: m.run.id, progress: []apply.Event{
			{Action: m.run.plan.Actions[0], Kind: apply.Progress, Done: 1_000, Total: -1},
		}})
		return update(t, m, key("ctrl+c"))
	}},
	{"result", func(t *testing.T, m Model) Model {
		m = press(t, moveTo(t, m, "kubectl"), "space", "s", "y")
		return update(t, m, applyDoneMsg{res: apply.Result{Done: m.run.plan.Actions}, takeover: hint{copies: 2}})
	}},
}

func TestEveryModeFitsWindow(t *testing.T) {
	d, st := kubectlInstalled(t)
	d.FirstRun = true
	d.Adopted = []string{"cli:kubectl", "krew:neat", "helm-repo:a", "helm-plugin:diff"}
	d.Version = "v0.2.0-with-a-long-suffix"
	d.CronStatus = func(context.Context) ([]string, error) {
		return []string{"10 11 * * 1-5 /opt/kgear sync # kgear"}, nil
	}
	k := st.CLIs["k9s"]
	k.Conflicts = []string{"/a/very/long/path/that/goes/on/and/on/and/on/and/on/bin/k9s"}
	st.CLIs["k9s"] = k
	for _, size := range [][2]int{{60, 15}, {80, 24}, {120, 30}, {200, 50}, {330, 80}} {
		for _, ms := range modeSetups {
			m := resize(t, newTestModel(t, d, st), size[0], size[1])
			m = ms.setup(t, m)
			v := view(m)
			lines := strings.Split(v, "\n")
			if len(lines) > size[1] {
				t.Fatalf("%dx%d %s: %d lines:\n%s", size[0], size[1], ms.name, len(lines), plain(v))
			}
			for _, l := range lines {
				if w := lipgloss.Width(l); w > size[0] {
					t.Fatalf("%dx%d %s: width %d > %d: %q", size[0], size[1], ms.name, w, size[0], plain(l))
				}
			}
			if !strings.Contains(lines[0], "kgear") {
				t.Fatalf("%dx%d %s: no header:\n%s", size[0], size[1], ms.name, plain(v))
			}
			if size[0] >= 80 && ms.name == "help" && !strings.Contains(plain(v), "press any key to close") {
				t.Fatalf("%dx%d help clipped:\n%s", size[0], size[1], plain(v))
			}
		}
	}
}

// The cursor row stays on screen at every size, also near section headers.
func TestCursorVisibleAtEverySize(t *testing.T) {
	d, st := systemState(t)
	for _, size := range [][2]int{{60, 15}, {80, 24}, {120, 30}} {
		m := resize(t, newTestModel(t, d, st), size[0], size[1])
		for _, r := range m.visibleRows() {
			mm := moveTo(t, m, r.name)
			if l := rowLine(plain(view(mm)), r.name); !strings.Contains(l, "▌") {
				t.Fatalf("%v: cursor on %s not visible:\n%s", size, r.name, plain(view(mm)))
			}
		}
	}
}

func TestFrameDroppedWhenNarrow(t *testing.T) {
	d, st := kubectlInstalled(t)
	m := newTestModel(t, d, st)
	if v := plain(view(m)); !strings.Contains(v, "╭") || !strings.Contains(v, "╯") {
		t.Fatalf("80x24 without a panel:\n%s", v)
	}
	if v := plain(view(resize(t, m, 60, 15))); strings.Contains(v, "╭") || strings.Contains(v, "│") {
		t.Fatalf("60x15 with a panel:\n%s", v)
	}
}

// layout is the single source of the geometry the view draws.
func TestLayoutGeometry(t *testing.T) {
	d, st := kubectlInstalled(t)
	m := newTestModel(t, d, st)
	l := m.layout()
	// One column of padding each side inside the border.
	if !l.framed || l.details.w != 0 || l.list.x != 2 || l.list.w != 76 || l.body.h != 19 {
		t.Fatalf("80x24 layout %+v", l)
	}
	l = resize(t, m, 120, 30).layout()
	if l.details.w == 0 || 1+l.list.w+1+1+l.details.w != 118 || l.details.x != l.list.x+l.list.w+2 {
		t.Fatalf("120x30 layout %+v", l)
	}
	l = resize(t, m, 60, 15).layout()
	if l.framed || l.list.w != 60 {
		t.Fatalf("60x15 layout %+v", l)
	}
	// The visible rows are where the view draws them.
	m = resize(t, m, 80, 24)
	l = m.layout()
	lines := strings.Split(plain(view(m)), "\n")
	r, _ := m.currentRow()
	if l.rows.y+m.cursorLine()-m.offset[m.tab] >= len(lines) || !strings.Contains(lines[l.rows.y+m.cursorLine()-m.offset[m.tab]], r.name) {
		t.Fatalf("cursor row %s not at y %d:\n%s", r.name, l.rows.y+m.cursorLine()-m.offset[m.tab], strings.Join(lines, "\n"))
	}
}

// The cursor stays on the same tool when a refresh regroups the rows.
func TestRefreshKeepsCursorOnTool(t *testing.T) {
	d, st := kubectlInstalled(t)
	f := &fakes{doneAll: true}
	d = f.deps(d)
	a := mustV(t, "2.14.0")
	st.CLIs["stern"] = plan.CLIState{Available: []version.V{a}}
	after := plan.State{CLIs: map[string]plan.CLIState{}, HaveKubectl: true}
	for n, cs := range st.CLIs {
		after.CLIs[n] = cs
	}
	after.CLIs["stern"] = plan.CLIState{Installed: []version.V{a}, Active: &a, Available: []version.V{a}}
	d.Observe = func(context.Context, *config.Config) plan.State { return after }
	m := press(t, moveTo(t, newTestModel(t, d, st), "stern"), "space", "s")
	m = pressDrive(t, m, "y")
	if m.mode != modeResult {
		t.Fatalf("mode %v", m.mode)
	}
	m = pressDrive(t, m, "enter")
	if r, _ := m.currentRow(); r.name != "stern" {
		t.Fatalf("cursor on %q after the refresh, want stern:\n%s", r.name, plain(view(m)))
	}
	if r, _ := m.currentRow(); r.section != secManaged {
		t.Fatalf("stern not regrouped into MANAGED")
	}
}

func TestFirstObserveKeepsCursorOnTool(t *testing.T) {
	d, st := systemState(t)
	d.FirstRun = false
	d.Catalog = testCatalog(t)
	m := press(t, resize(t, New(d), 80, 24), fmt.Sprint(tabCLIs+1))
	m = moveTo(t, m, "k9s") // still loading: k9s is AVAILABLE
	m = update(t, m, stateMsg{st: st})
	if r, _ := m.currentRow(); r.name != "k9s" {
		t.Fatalf("cursor on %q after the first observe, want k9s", r.name)
	}
	// A krew index arriving regroups the krew tab the same way.
	d2, st2 := kubectlInstalled(t)
	d2.Config.Krew.Plugins = []string{"neat"}
	st2.KrewPresent = true
	st2.KrewPlugins = map[string]string{"zz": "v1"}
	k := press(t, newTestModel(t, d2, st2), "tab")
	k = moveTo(t, k, "zz")
	k = update(t, k, krewIndexMsg{entries: []krew.IndexEntry{{Name: "aa"}, {Name: "bb"}, {Name: "neat"}}})
	if r, _ := k.currentRow(); r.name != "zz" {
		t.Fatalf("cursor on %q after the krew index, want zz", r.name)
	}
}

// A resize or state message while another screen is open must not move
// the table's scroll position.
func TestScrollStableOutsideListModes(t *testing.T) {
	d, st := kubectlInstalled(t)
	var idx []krew.IndexEntry
	for i := range 100 {
		idx = append(idx, krew.IndexEntry{Name: fmt.Sprintf("plugin-%03d", i)})
	}
	m := update(t, newTestModel(t, d, st), krewIndexMsg{entries: idx})
	m = press(t, m, "tab", "G")
	off := m.offset[m.tab]
	for _, keys := range [][]string{{"?"}, {"s"}} {
		mm := press(t, m, keys...)
		mm = resize(t, mm, 80, 24)
		mm = update(t, mm, stateMsg{seq: mm.obsSeq, st: st})
		mm = update(t, mm, krewIndexMsg{entries: idx})
		if mm.offset[mm.tab] != off {
			t.Fatalf("%v: offset %d, want %d", keys, mm.offset[mm.tab], off)
		}
	}
}

// screenLines are checked before View clamps them: a frame that does not
// fit must fail here. Every screen, in every theme, at every size.
func TestFrameLinesExactBeforeClamp(t *testing.T) {
	d, st := kubectlInstalled(t)
	d.FirstRun = true
	d.Adopted = []string{"cli:kubectl", "krew:neat", "helm-repo:a", "helm-plugin:diff"}
	d.Version = "v0.2.0-with-a-long-suffix"
	d.CronStatus = func(context.Context) ([]string, error) {
		return []string{"10 11 * * 1-5 /opt/kgear sync # kgear"}, nil
	}
	type screen struct {
		name  string
		setup func(t *testing.T, w, h int) Model
	}
	var screens []screen
	for _, ms := range modeSetups {
		screens = append(screens, screen{ms.name, func(t *testing.T, w, h int) Model {
			return ms.setup(t, resize(t, newTestModel(t, d, st), w, h))
		}})
	}
	for _, hs := range healthSetups {
		screens = append(screens, screen{hs.name, func(t *testing.T, w, h int) Model {
			return hs.setup(t, resize(t, healthScreenModel(t), w, h))
		}})
	}
	for _, hs := range homeSetups {
		screens = append(screens, screen{hs.name, func(t *testing.T, w, h int) Model {
			return resize(t, hs.setup(t), w, h)
		}})
	}
	// Release channels and ages, in the picker (prereleases shown) and
	// the details pane or overlay.
	dated := func(t *testing.T, w, h int) Model {
		dd, dst := talosDated(t)
		return moveTo(t, atTestNow(resize(t, newTestModel(t, dd, dst), w, h)), "talosctl")
	}
	screens = append(screens,
		screen{"picker dated", func(t *testing.T, w, h int) Model { return press(t, dated(t, w, h), "enter", "ctrl+p") }},
		screen{"details dated", func(t *testing.T, w, h int) Model {
			m := dated(t, w, h)
			if !m.wide() {
				m = press(t, m, "i")
			}
			return m
		}},
	)
	sizes := [][2]int{{60, 15}, {70, 16}, {80, 24}, {110, 30}, {120, 30}, {150, 40}, {200, 50}, {330, 80}}
	for _, th := range Themes {
		for _, size := range sizes {
			// Past maxFrameWidth the frame is capped and centred: framed
			// lines are a margin of spaces and then exactly maxFrameWidth
			// cells.
			fw := min(size[0], maxFrameWidth)
			margin := (size[0] - fw) / 2
			for _, sc := range screens {
				m := withTheme(sc.setup(t, size[0], size[1]), th)
				what := fmt.Sprintf("%s %v %s", th, size, sc.name)
				lines := m.screenLines()
				if len(lines) != size[1] {
					t.Fatalf("%s: %d lines, want %d", what, len(lines), size[1])
				}
				framed := m.layout().framed
				for i, l := range lines {
					w := lipgloss.Width(l)
					if w > size[0] {
						t.Fatalf("%s line %d: width %d: %q", what, i, w, plain(l))
					}
					if !framed || i == 0 || i >= size[1]-2 {
						continue
					}
					pl := plain(l)
					if !strings.HasPrefix(pl, strings.Repeat(" ", margin)) {
						t.Fatalf("%s line %d: no %d-space margin: %q", what, i, margin, pl)
					}
					p := []rune(pl[margin:])
					first, last := string(p[0]), string(p[len(p)-1])
					if w != margin+fw || !strings.Contains("╭│╰", first) || !strings.Contains("╮│╯", last) {
						t.Fatalf("%s line %d not a full framed line (width %d): %q", what, i, w, plain(l))
					}
				}
			}
		}
	}
}

func TestPickerErrorWrapsInPane(t *testing.T) {
	d, st := kubectlInstalled(t)
	msg := "GitHub API rate limit exceeded for this address; try again in an hour or set a token"
	d.Versions = func(context.Context, string) ([]version.V, error) { return nil, errors.New(msg) }
	m := resize(t, moveTo(t, newTestModel(t, d, st), "kubectl"), 120, 30)
	m = pressDrive(t, m, "enter")
	l := m.layout()
	var pane []string
	for _, line := range strings.Split(plain(view(m)), "\n") {
		if r := []rune(line); len(r) >= l.details.x+l.details.w {
			pane = append(pane, string(r[l.details.x:l.details.x+l.details.w]))
		}
	}
	if v := flat(strings.Join(pane, "\n")); !strings.Contains(v, msg) {
		t.Fatalf("picker error cut in the pane:\n%s", plain(view(m)))
	}
}

// The tee where the details separator meets the top border is always
// drawn, also with all six tabs and large counts at 110 columns; Home,
// which has no pane, draws the same labels.
func TestTopBorderJunction(t *testing.T) {
	d, st := kubectlInstalled(t)
	for i := range 1500 {
		d.Config.Krew.Plugins = append(d.Config.Krew.Plugins, fmt.Sprintf("p%04d", i))
	}
	d.Config.Helm.Repos = map[string]string{}
	for i := range 250 {
		d.Config.Helm.Repos[fmt.Sprintf("r%03d", i)] = "https://x.example"
	}
	d.Doctor = func(context.Context, doctor.Scope) ([]doctor.Check, error) {
		return []doctor.Check{{Name: "path-bin", Status: doctor.FAIL, Detail: "not on PATH"}}, nil
	}
	for _, loaded := range []bool{false, true} {
		m := resize(t, newTestModel(t, d, st), 110, 30)
		if loaded {
			m = drive(t, m, m.Init())
		}
		l := m.layout()
		lines := strings.Split(plain(view(m)), "\n")
		for _, c := range []struct {
			y   int
			tee rune
		}{{1, '┬'}, {len(lines) - 3, '┴'}} {
			r := []rune(lines[c.y])
			if sx := l.sepX(); sx < 0 || sx >= len(r) || r[sx] != c.tee {
				t.Fatalf("loaded %v: no %c at column %d of %q", loaded, c.tee, sx, lines[c.y])
			}
		}
		if !strings.Contains(lines[1], "Health") || len(l.tabs) != numTabs {
			t.Fatalf("loaded %v: sixth tab missing: %q", loaded, lines[1])
		}
		home := press(t, m, fmt.Sprint(tabHome+1)).layout()
		for i := range l.tabs {
			if home.tabs[i].w != l.tabs[i].w {
				t.Fatalf("loaded %v: tab %d is %d wide on Home, %d on CLIs", loaded, i, home.tabs[i].w, l.tabs[i].w)
			}
		}
	}
}

// The visible rows are built once per update and reused by the view; any
// change that affects them rebuilds them.
func TestRowsCacheInvalidated(t *testing.T) {
	d, st := kubectlInstalled(t)
	check := func(what string, m Model) {
		t.Helper()
		if !m.rowsOK || m.rowsTab != m.tab {
			t.Fatalf("%s: rows not cached", what)
		}
		// Empty rows would compare equal to anything stale: the check
		// would prove nothing.
		if len(m.rowsBuf) == 0 {
			t.Fatalf("%s: no rows on tab %d; the check proves nothing", what, m.tab)
		}
		if got, want := m.visibleRows(), m.filtered(m.tab); !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: cached rows stale:\n%v\nwant\n%v", what, got, want)
		}
		if !m.countsOK || m.counts != m.computeCounts() {
			t.Fatalf("%s: cached apply counts stale: %+v ok %v, want %+v", what, m.counts, m.countsOK, m.computeCounts())
		}
	}
	m := newTestModel(t, d, st)
	check("start", m)
	m = press(t, moveTo(t, m, "argocd"), "space")
	check("toggle", m)
	m = press(t, m, "p")
	check("policy", m)
	m = typeText(t, press(t, m, "/"), "ku")
	check("filter", m)
	m = update(t, m, krewIndexMsg{entries: []krew.IndexEntry{{Name: "neat"}}})
	check("index", m)
	m = press(t, m, "esc", "tab")
	if m.tab != tabKrew {
		t.Fatalf("tab: tab %d", m.tab)
	}
	check("tab", m)
	st.CLIs["argocd"] = plan.CLIState{System: &plan.SystemCopy{Path: "/usr/bin/argocd"}}
	m = update(t, press(t, m, "shift+tab"), stateMsg{seq: m.obsSeq, st: st})
	check("state", m)
	// Every key that edits the selection.
	// kubectl gets a newer patch so u and U change the plan.
	k := st.CLIs["kubectl"]
	k.Available = []version.V{mustV(t, "1.34.5"), mustV(t, "1.34.2")}
	st.CLIs["kubectl"] = k
	m = update(t, m, stateMsg{seq: m.obsSeq, st: st})
	for _, k := range []string{"u", "ctrl+z", "U", "ctrl+z", "ctrl+y", "A", "N"} {
		m = moveTo(t, m, "kubectl")
		before := m.computeCounts()
		m = press(t, m, k)
		if m.computeCounts() == before {
			t.Fatalf("%s did not change the plan; the check proves nothing", k)
		}
		check(k, m)
	}
	m = update(t, m, tea.MouseClickMsg{X: m.layout().list.x + 2, Y: m.layout().rows.y + 1, Button: tea.MouseLeft})
	check("marker click", m)
	m = update(t, m, tea.MouseWheelMsg{Button: tea.MouseWheelDown})
	check("wheel", m)
	f := &fakes{}
	m.d = f.deps(m.d)
	m = pressDrive(t, m, "w")
	check("save", m)
	m = press(t, moveTo(t, m, "kubectl"), "enter", "enter")
	check("picker pin", m)
	m = press(t, m, fmt.Sprint(tabKrew+1))
	if m.tab != tabKrew {
		t.Fatalf("number key: tab %d", m.tab)
	}
	check("number key", m)
	m = press(t, m, fmt.Sprint(tabRepos+1), "a")
	if m.tab != tabRepos || m.mode != modeAdd {
		t.Fatalf("a on Helm repos: tab %d mode %v", m.tab, m.mode)
	}
	m = typeText(t, m, "x")
	m = typeText(t, press(t, m, "tab"), "https://x.example")
	m = press(t, m, "enter")
	if m.mode != modeBrowse || m.draft.Helm.Repos["x"] != "https://x.example" {
		t.Fatalf("add: mode %v repos %v", m.mode, m.draft.Helm.Repos)
	}
	check("add", m)
	// The apply flow and the observe that follows it.
	m = update(t, m, stateMsg{seq: m.obsSeq, st: st})
	check("helm looked up", m)
	m.d.Observe = func(context.Context, *config.Config) plan.State { return st }
	m, cmd := startRun(t, press(t, m, fmt.Sprint(tabCLIs+1)))
	if m.tab != tabCLIs {
		t.Fatalf("apply from tab %d", m.tab)
	}
	check("applying", m)
	m, next := finishRun(t, m, cmd)
	check("apply done", m)
	var state tea.Msg
	for _, msg := range messages(next) {
		if _, ok := msg.(stateMsg); ok {
			state = msg
		}
	}
	m = press(t, m, "enter")
	check("result left", m)
	m = update(t, m, state)
	check("state after apply", m)
}

func TestHelpFitsSmallWindows(t *testing.T) {
	d, st := kubectlInstalled(t)
	m := press(t, resize(t, newTestModel(t, d, st), 60, 15), "?")
	seen := plain(view(m))
	for range 40 {
		m = press(t, m, "j")
		if m.mode != modeHelp {
			t.Fatal("j closed the help")
		}
		seen += plain(view(m))
	}
	for _, want := range []string{"Move", "Select", "View", "Apply", "Other", "quit", "this help", fmt.Sprintf("1-%d", numTabs)} {
		if !strings.Contains(seen, want) {
			t.Fatalf("help at 60x15 never shows %q:\n%s", want, seen)
		}
	}
	if m = press(t, m, "x"); m.mode != modeBrowse {
		t.Fatal("other keys do not close the help")
	}
	// Apply holds only apply; quit and help are under Other.
	for _, g := range helpGroups {
		for _, k := range g.keys {
			if (k[0] == "q" || k[0] == "?") && g.title != "Other" {
				t.Fatalf("%s is in %s", k[0], g.title)
			}
		}
	}
}

// The add dialog hides the rows behind it.
func TestAddDialogHidesRows(t *testing.T) {
	d, st := kubectlInstalled(t)
	d.Config.Helm.Repos = map[string]string{"jetstack": "https://charts.jetstack.io"}
	st.HaveHelm = true
	st.HelmRepos = map[string]string{"jetstack": "https://charts.jetstack.io"}
	m := press(t, newTestModel(t, d, st), "tab", "tab", "a")
	for _, l := range strings.Split(plain(view(m)), "\n") {
		r := []rune(l)
		// Inside the panel, a box line has only spaces between the panel
		// border and the box border.
		if strings.Contains(l, "Add a helm repo") || strings.Contains(l, "Name    ") || strings.Contains(l, "URL     h") {
			inner := string(r[1:])
			box := strings.IndexAny(inner, "╭│╰")
			if strings.TrimSpace(inner[:box]) != "" {
				t.Fatalf("row fragment beside the dialog: %q", l)
			}
		}
	}
}

func TestDetailsSaysUpdate(t *testing.T) {
	d, st := systemState(t)
	d.FirstRun = false
	h0 := mustV(t, "3.19.0")
	hs := st.CLIs["helm"]
	hs.Installed, hs.Active = []version.V{h0}, &h0
	st.CLIs["helm"] = hs
	m := moveTo(t, resize(t, newTestModel(t, d, st), 120, 30), "helm")
	if v := plain(view(m)); !strings.Contains(v, "update to 3.19.2") || strings.Contains(v, "install 3.19.2") {
		t.Fatalf("managed helm with a newer release:\n%s", v)
	}
	d, st = systemState(t)
	d.FirstRun = false
	m = moveTo(t, resize(t, newTestModel(t, d, st), 120, 30), "helm")
	if v := plain(view(m)); !strings.Contains(v, "on apply  install 3.19.2") {
		t.Fatalf("unmanaged helm:\n%s", v)
	}
}

// With the pane shown the message line still carries the description,
// and a status message replaces it.
func TestMessageLineWithPane(t *testing.T) {
	d, st := kubectlInstalled(t)
	m := resize(t, moveTo(t, newTestModel(t, d, st), "kubectl"), 120, 30)
	lines := strings.Split(plain(view(m)), "\n")
	if msg := lines[len(lines)-2]; strings.TrimSpace(msg) == "" {
		t.Fatalf("blank message line at 120 cols:\n%s", strings.Join(lines, "\n"))
	}
	m = press(t, moveTo(t, m, "stern"), "space") // sets nothing, but r does
	m.setStatus("hello status", toneDim)
	lines = strings.Split(plain(view(m)), "\n")
	if msg := lines[len(lines)-2]; !strings.Contains(msg, "hello status") {
		t.Fatalf("status not on the message line: %q", msg)
	}
}
