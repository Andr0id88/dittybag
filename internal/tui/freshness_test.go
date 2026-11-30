package tui

import (
	"context"
	"errors"
	"strings"
	"testing"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/Andr0id88/dittybag/internal/apply"
	"github.com/Andr0id88/dittybag/internal/config"
	"github.com/Andr0id88/dittybag/internal/plan"
	"github.com/Andr0id88/dittybag/internal/version"
)

// header is the plain first line of the view.
func header(m Model) string {
	return strings.Split(plain(view(m)), "\n")[0]
}

// statusOf is the plain STATUS cell of the named CLI row.
func statusOf(t *testing.T, m Model, name string) string {
	t.Helper()
	return rowCells(t, m, name)[2].text
}

// A CLI ticked while its releases are being fetched is not an error: the
// header says checking… instead of counts, and once the releases are in,
// the counts come back.
func TestJustTickedIsNotAnError(t *testing.T) {
	d, st := kubectlInstalled(t)
	d.Observe = func(context.Context, *config.Config) plan.State { return st }
	m := press(t, moveTo(t, newTestModel(t, d, st), "stern"), "space")
	if !m.loading || statusOf(t, m, "stern") != "checking..." {
		t.Fatalf("stern not checking: loading %v status %q", m.loading, statusOf(t, m, "stern"))
	}
	h := header(m)
	if strings.Contains(h, "error") || !strings.Contains(h, "checking…") || strings.Contains(h, "to install") {
		t.Fatalf("header while checking: %q", h)
	}
	if _, _, _, errs, _ := m.applyCounts(); errs != 0 {
		t.Fatalf("errors counted while checking: %d", errs)
	}
	// The releases arrive: the counts come back.
	s := st
	s.CLIs = map[string]plan.CLIState{"kubectl": st.CLIs["kubectl"], "k9s": st.CLIs["k9s"],
		"stern": {Available: []version.V{mustV(t, "1.33.0")}}}
	m = update(t, m, stateMsg{seq: m.obsSeq, st: s})
	if h := header(m); strings.Contains(h, "checking") || !strings.Contains(h, "2 to install") {
		t.Fatalf("header after the lookup: %q", h)
	}
	// A lookup that came back empty is a real error once loaded.
	m = press(t, moveTo(t, m, "argocd"), "space")
	m = update(t, m, stateMsg{seq: m.obsSeq, st: s})
	if h := header(m); !strings.Contains(h, "1 error") {
		t.Fatalf("header with an unresolvable CLI loaded: %q", h)
	}
}

// helm, ticked because a helm repo needs it, is checked the same way.
func TestAutoTickedHelmIsNotAnError(t *testing.T) {
	d, st := kubectlInstalled(t)
	d.Observe = func(context.Context, *config.Config) plan.State { return st }
	m := press(t, newTestModel(t, d, st), "tab", "tab", "a")
	m = typeText(t, m, "jetstack")
	m = typeText(t, press(t, m, "tab"), "https://charts.jetstack.io")
	m = press(t, m, "enter")
	if _, ok := m.draft.CLIs["helm"]; !ok || !m.loading {
		t.Fatalf("helm not auto-ticked and checked: loading %v", m.loading)
	}
	if h := header(m); strings.Contains(h, "error") || !strings.Contains(h, "checking…") {
		t.Fatalf("header while helm is checked: %q", h)
	}
}

// s while versions are still loading refuses: no save, no apply.
func TestApplyRefusedWhileChecking(t *testing.T) {
	d, st := kubectlInstalled(t)
	f := &fakes{doneAll: true}
	d = f.deps(d)
	d.Observe = func(context.Context, *config.Config) plan.State { return st }
	m := press(t, moveTo(t, newTestModel(t, d, st), "stern"), "space")
	nm, cmd := m.Update(key("s"))
	m = nm.(Model)
	if cmd != nil {
		runCmd(cmd)
	}
	if m.mode != modeBrowse || !strings.Contains(plain(view(m)), "still checking versions, try again in a moment") {
		t.Fatalf("s while checking: mode %v\n%s", m.mode, plain(view(m)))
	}
	m = press(t, m, "y")
	if got := f.order(); len(got) != 0 {
		t.Fatalf("s while checking called %v", got)
	}
}

// startRun presses s and y and steps the run until Apply's events start;
// it returns the model on the applying screen and the command that waits
// for the next event.
func startRun(t *testing.T, m Model) (Model, tea.Cmd) {
	t.Helper()
	m = press(t, m, "s")
	if m.mode != modeConfirm {
		t.Fatalf("s: mode %v status %q", m.mode, m.status)
	}
	nm, cmd := m.Update(key("y"))
	m = nm.(Model)
	nm, cmd = m.Update(cmd()) // saved: starts the run
	m = nm.(Model)
	if m.mode != modeApplying {
		t.Fatalf("after save: mode %v", m.mode)
	}
	return m, runStart(t, cmd)
}

// finishRun feeds the run's events until Apply is done and returns what
// the done message started, unrun.
func finishRun(t *testing.T, m Model, cmd tea.Cmd) (Model, tea.Cmd) {
	t.Helper()
	for range 100 {
		msg := cmd()
		nm, next := m.Update(msg)
		m = nm.(Model)
		if _, done := msg.(applyDoneMsg); done {
			return m, next
		}
		cmd = next
	}
	t.Fatal("the run never finished")
	return m, nil
}

// messages runs cmd and every batch inside it and returns the messages,
// without spinner ticks.
func messages(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	switch msg := cmd().(type) {
	case nil, spinner.TickMsg:
		return nil
	case tea.BatchMsg:
		var out []tea.Msg
		for _, c := range msg {
			out = append(out, messages(c)...)
		}
		return out
	default:
		return []tea.Msg{msg}
	}
}

func fits(t *testing.T, m Model, what string) {
	t.Helper()
	for _, size := range [][2]int{{60, 15}, {80, 24}, {120, 30}} {
		mm := update(t, m, tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		lines := mm.screenLines()
		if len(lines) > size[1] {
			t.Fatalf("%s %v: %d lines", what, size, len(lines))
		}
		for _, l := range lines {
			if w := lipgloss.Width(l); w > size[0] {
				t.Fatalf("%s %v: width %d: %q", what, size, w, plain(l))
			}
		}
	}
}

// The header follows the run: applying… while it runs, the outcome on the
// result screen, never the plan counts from before.
func TestHeaderDuringAndAfterApply(t *testing.T) {
	d, st := removalState(t)
	f := &fakes{doneAll: true}
	d = f.deps(d)
	m, cmd := startRun(t, press(t, moveTo(t, newTestModel(t, d, st), "k9s"), "space"))
	if h := header(m); !strings.Contains(h, "applying…") || strings.Contains(h, "to install") || strings.Contains(h, "to remove") {
		t.Fatalf("header while applying: %q", h)
	}
	fits(t, m, "applying")
	m, _ = finishRun(t, m, cmd)
	if m.mode != modeResult {
		t.Fatalf("mode %v", m.mode)
	}
	if h := header(m); !strings.Contains(h, "5 changes") || strings.Contains(h, "failed") || strings.Contains(h, "to install") {
		t.Fatalf("header on the result screen: %q", h)
	}
	fits(t, m, "result")

	// One failure is named next to the changes.
	d, st = removalState(t)
	f = &fakes{result: apply.Result{
		Done:   []plan.Action{{Kind: plan.MoveAside, Name: "kubectl", From: "/home/u/.local/bin/kubectl", To: "/home/u/.local/bin/kubectl.pre-dittybag"}},
		Failed: []apply.Failure{{Action: plan.Action{Kind: plan.InstallCLI, Name: "kubectl", To: "1.34.2"}, Err: errors.New("checksum mismatch")}},
	}}
	d = f.deps(d)
	m = pressDrive(t, press(t, newTestModel(t, d, st), "s"), "y")
	if h := header(m); !strings.Contains(h, "1 change · 1 failed") || strings.Contains(h, "to install") {
		t.Fatalf("header with a failure: %q", h)
	}
	fits(t, m, "result with a failure")
}

// The machine is observed again as soon as Apply is done. Until that state
// arrives the rows the run touched say checking... and the header
// checking…, also after leaving the result screen; enter does not start
// a second observe.
func TestReobserveAfterApply(t *testing.T) {
	d, st := removalState(t)
	f := &fakes{doneAll: true}
	d = f.deps(d)
	observed := 0
	k := mustV(t, "1.34.2")
	after := plan.State{CLIs: map[string]plan.CLIState{
		"kubectl": {Installed: []version.V{k}, Active: &k, Available: []version.V{k}},
	}, HaveKubectl: true}
	d.Observe = func(context.Context, *config.Config) plan.State { observed++; return after }
	m, cmd := startRun(t, press(t, moveTo(t, newTestModel(t, d, st), "k9s"), "space"))
	m, next := finishRun(t, m, cmd)
	if !m.loading {
		t.Fatal("not loading after the apply finished")
	}
	var state *stateMsg
	for _, msg := range messages(next) {
		if s, ok := msg.(stateMsg); ok {
			state = &s
		}
	}
	if state == nil || observed != 1 {
		t.Fatalf("the apply's end did not observe: observed %d", observed)
	}
	// Leave the result screen before the state arrives.
	nm, cmd := m.Update(key("enter"))
	m = nm.(Model)
	if m.mode != modeBrowse {
		t.Fatalf("enter: mode %v", m.mode)
	}
	messages(cmd)
	if observed != 1 {
		t.Fatalf("enter observed again: %d", observed)
	}
	for _, n := range []string{"kubectl", "k9s"} {
		if s := statusOf(t, m, n); s != "checking..." {
			t.Fatalf("%s after the result screen: %q, want checking...", n, s)
		}
	}
	if h := header(m); !strings.Contains(h, "checking…") || strings.Contains(h, "to install") || strings.Contains(h, "to remove") {
		t.Fatalf("header after the result screen: %q", h)
	}
	fits(t, m, "browse while checking")
	m = update(t, m, *state)
	if m.loading || statusOf(t, m, "kubectl") != "✓ up to date" {
		t.Fatalf("after the state: loading %v kubectl %q", m.loading, statusOf(t, m, "kubectl"))
	}
	if h := header(m); strings.Contains(h, "checking") || !strings.Contains(h, "nothing to apply") {
		t.Fatalf("header after the state: %q", h)
	}
}

// When the state arrives while the result screen is still open, enter
// shows it at once.
func TestReobserveDoneBeforeEnter(t *testing.T) {
	d, st := removalState(t)
	f := &fakes{doneAll: true}
	d = f.deps(d)
	k := mustV(t, "1.34.2")
	after := plan.State{CLIs: map[string]plan.CLIState{
		"kubectl": {Installed: []version.V{k}, Active: &k, Available: []version.V{k}},
	}, HaveKubectl: true}
	observed := 0
	d.Observe = func(context.Context, *config.Config) plan.State { observed++; return after }
	m := pressDrive(t, press(t, moveTo(t, newTestModel(t, d, st), "k9s"), "space", "s"), "y")
	if m.mode != modeResult || m.loading || observed != 1 {
		t.Fatalf("mode %v loading %v observed %d", m.mode, m.loading, observed)
	}
	m = pressDrive(t, m, "enter")
	if observed != 1 || m.loading || statusOf(t, m, "kubectl") != "✓ up to date" {
		t.Fatalf("observed %d loading %v kubectl %q", observed, m.loading, statusOf(t, m, "kubectl"))
	}
}
