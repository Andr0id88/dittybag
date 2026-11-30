package tui

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/Andr0id88/kgear/internal/apply"
	"github.com/Andr0id88/kgear/internal/config"
	"github.com/Andr0id88/kgear/internal/plan"
	"github.com/Andr0id88/kgear/internal/version"
)

// drive runs cmd and feeds every message it produces back into the model
// until no command is left. Spinner ticks are dropped.
func drive(t *testing.T, m Model, cmd tea.Cmd) Model {
	t.Helper()
	queue := []tea.Cmd{cmd}
	for len(queue) > 0 {
		c := queue[0]
		queue = queue[1:]
		if c == nil {
			continue
		}
		msg := c()
		switch msg := msg.(type) {
		case nil, spinner.TickMsg:
			continue
		case tea.BatchMsg:
			queue = append(queue, msg...)
			continue
		}
		nm, next := m.Update(msg)
		m = nm.(Model)
		queue = append(queue, next)
	}
	return m
}

// runStart is the command that starts Apply among the ones a saved
// config returns; the frame and spinner ticks are left out.
func runStart(t *testing.T, cmd tea.Cmd) tea.Cmd {
	t.Helper()
	b, ok := cmd().(tea.BatchMsg)
	if !ok || len(b) == 0 || b[0] == nil {
		t.Fatalf("saved config started %T, want a batch", cmd())
	}
	return b[0]
}

// pressDrive presses k and drives whatever it starts.
func pressDrive(t *testing.T, m Model, k string) Model {
	t.Helper()
	nm, cmd := m.Update(key(k))
	return drive(t, nm.(Model), cmd)
}

// talosState: talosctl tracks latest with 1.11.3 installed and active.
func talosState(t *testing.T) (Deps, plan.State) {
	a := mustV(t, "1.11.3")
	cfg := &config.Config{Version: 1, CLIs: map[string]config.Policy{"talosctl": {Kind: config.TrackLatest}}}
	st := plan.State{CLIs: map[string]plan.CLIState{
		"talosctl": {
			Installed: []version.V{mustV(t, "1.10.7"), a}, Active: &a,
			Available: []version.V{mustV(t, "1.12.0-beta.1"), mustV(t, "1.11.3"), mustV(t, "1.11.2"), mustV(t, "1.10.7"), mustV(t, "1.9.6")},
		},
	}}
	return Deps{Config: cfg}, st
}

// pickerLine is the plain picker line holding v.
func pickerLine(m Model, v string) string {
	for _, l := range strings.Split(plain(view(m)), "\n") {
		if strings.Contains(l, " "+v+" ") || strings.HasSuffix(l, " "+v) {
			return l
		}
	}
	return ""
}

func TestPickerPinsChosenVersion(t *testing.T) {
	d, st := talosState(t)
	m := press(t, moveTo(t, newTestModel(t, d, st), "talosctl"), "enter")
	if m.mode != modePicker {
		t.Fatalf("enter did not open the picker: mode %v", m.mode)
	}
	if l := pickerLine(m, "1.11.3"); !strings.Contains(l, "installed") || !strings.Contains(l, "active") {
		t.Fatalf("active version not marked: %q\n%s", l, plain(view(m)))
	}
	if l := pickerLine(m, "1.10.7"); !strings.Contains(l, "installed") || strings.Contains(l, "active") {
		t.Fatalf("inactive installed version: %q", l)
	}
	// Installed first (active, then newest), then the rest newest first.
	v := plain(view(m))
	order := []string{"1.11.3", "1.10.7", "1.11.2", "1.9.6"}
	last := -1
	for _, s := range order {
		i := strings.Index(v, " "+s)
		if i < 0 || i < last {
			t.Fatalf("order %v wrong:\n%s", order, v)
		}
		last = i
	}
	// Choose 1.11.2: cursor starts on the active version.
	m = press(t, pickTo(t, m, "1.11.2"), "enter")
	if m.mode != modeBrowse {
		t.Fatalf("picker still open: %v", m.mode)
	}
	if got := m.Draft().CLIs["talosctl"]; got != pinned(t, "1.11.2") {
		t.Fatalf("policy %+v, want pin 1.11.2", got)
	}
	// esc closes without a change.
	m = press(t, m, "enter", "down", "esc")
	if m.mode != modeBrowse || m.Draft().CLIs["talosctl"] != pinned(t, "1.11.2") {
		t.Fatalf("esc changed something: %v %+v", m.mode, m.Draft().CLIs["talosctl"])
	}
}

// pickTo moves the picker cursor down to v.
func pickTo(t *testing.T, m Model, v string) Model {
	t.Helper()
	m = press(t, m, "g")
	for range 50 {
		if pickerCurrent(m) == v {
			return m
		}
		m = press(t, m, "down")
	}
	t.Fatalf("version %s not in the picker:\n%s", v, plain(view(m)))
	return m
}

func pickerCurrent(m Model) string {
	items := m.pick.items()
	if m.pick.cursor < len(items) {
		return items[m.pick.cursor].v.String()
	}
	return ""
}

func TestPickerHidesPrereleaseByDefault(t *testing.T) {
	d, st := talosState(t)
	m := press(t, moveTo(t, newTestModel(t, d, st), "talosctl"), "enter")
	if strings.Contains(view(m), "1.12.0-beta.1") {
		t.Fatalf("prerelease shown by default:\n%s", plain(view(m)))
	}
	if !strings.Contains(plain(view(m)), "ctrl+p") {
		t.Fatalf("no hint for prereleases:\n%s", plain(view(m)))
	}
	m = press(t, m, "ctrl+p")
	if l := pickerLine(m, "1.12.0-beta.1"); !strings.Contains(l, "1.12.0-beta.1  beta") {
		t.Fatalf("prerelease not marked: %q\n%s", l, plain(view(m)))
	}
	m = press(t, pickTo(t, m, "1.12.0-beta.1"), "enter")
	if got := m.Draft().CLIs["talosctl"]; got != pinned(t, "1.12.0-beta.1") {
		t.Fatalf("policy %+v", got)
	}
}

func TestPickerFetchesVersionsWhenMissing(t *testing.T) {
	d, st := kubectlInstalled(t) // kubectl pinned: Observe fetched nothing
	calls := 0
	var fail error
	d.Versions = func(_ context.Context, tool string) ([]version.V, error) {
		calls++
		if tool != "kubectl" {
			t.Errorf("fetched %s", tool)
		}
		return []version.V{mustV(t, "1.34.2"), mustV(t, "1.33.6")}, fail
	}
	m := moveTo(t, newTestModel(t, d, st), "kubectl")
	nm, cmd := m.Update(key("enter"))
	m = nm.(Model)
	if cmd == nil || !strings.Contains(view(m), "loading versions...") {
		t.Fatalf("no fetch started:\n%s", plain(view(m)))
	}
	m = drive(t, m, cmd)
	if calls != 1 || pickerLine(m, "1.33.6") == "" {
		t.Fatalf("calls %d, list:\n%s", calls, plain(view(m)))
	}
	// Reopening uses what was fetched.
	m = press(t, m, "esc", "enter")
	if calls != 1 || pickerLine(m, "1.33.6") == "" {
		t.Fatalf("refetched or lost: calls %d", calls)
	}

	// A failed fetch is an error line, not an empty list.
	fail = errors.New("GitHub rate limit")
	m = moveTo(t, newTestModel(t, d, st), "kubectl")
	m = pressDrive(t, m, "enter")
	v := plain(view(m))
	if !strings.Contains(v, "GitHub rate limit") || strings.Contains(v, "loading versions...") {
		t.Fatalf("fetch error not shown:\n%s", v)
	}
}

// removalState: k9s installed and unticked, kubectl to be taken over from
// an unmanaged binary, stern ticked but unresolvable.
func removalState(t *testing.T) (Deps, plan.State) {
	k := mustV(t, "0.50.6")
	cfg := &config.Config{Version: 1, CLIs: map[string]config.Policy{
		"k9s":     {Kind: config.TrackLatest},
		"kubectl": {Kind: config.TrackLatest},
	}}
	st := plan.State{CLIs: map[string]plan.CLIState{
		"k9s":     {Installed: []version.V{k}, Active: &k, Available: []version.V{k}},
		"kubectl": {Available: []version.V{mustV(t, "1.34.2")}, Conflicts: []string{"/home/u/.local/bin/kubectl"}},
	}, HaveKubectl: true}
	return Deps{Config: cfg}, st
}

func TestConfirmListsRemovalsAndTakeOvers(t *testing.T) {
	d, st := removalState(t)
	st.CLIs["stern"] = plan.CLIState{Err: errors.New("GitHub rate limit")}
	d.Config.CLIs["stern"] = config.Policy{Kind: config.TrackLatest}
	m := press(t, moveTo(t, newTestModel(t, d, st), "k9s"), "space", "s")
	if m.mode != modeConfirm {
		t.Fatalf("s did not open the confirm screen: %v status %q", m.mode, m.status)
	}
	raw := view(m)
	v := plain(raw)
	for _, want := range []string{
		"Install", "kubectl 1.34.2",
		"Switch",
		"Take over", "/home/u/.local/bin/kubectl -> /home/u/.local/bin/kubectl.pre-kgear",
		"Remove", "k9s 0.50.6",
		"1 item can't be applied", "stern: GitHub rate limit",
		"Apply 5 changes (2 removals)? [y/N]",
	} {
		if !strings.Contains(v, want) {
			t.Fatalf("missing %q:\n%s", want, v)
		}
	}
	if strings.Index(v, "can't be applied") > strings.Index(v, "Install") {
		t.Fatalf("errors not at the top:\n%s", v)
	}
	// The red foreground code, bold or not.
	red := strings.TrimPrefix(strings.SplitN(m.sty.err.Render("X"), "X", 2)[0], "\x1b[")
	for _, l := range strings.Split(raw, "\n") {
		if (strings.Contains(plain(l), "k9s 0.50.6") || strings.Contains(plain(l), "2 removals")) && !strings.Contains(l, red) {
			t.Fatalf("removal not red: %q", l)
		}
	}
}

// fakes records the order of SaveConfig and Apply calls.
type fakes struct {
	mu      sync.Mutex
	calls   []string
	saved   *config.Config
	saveFn  func() error
	result  apply.Result
	doneAll bool // every planned action succeeds
	err     error
	block   bool // Apply waits for ctx to be cancelled
}

func (f *fakes) deps(d Deps) Deps {
	d.SaveConfig = func(c *config.Config) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.calls = append(f.calls, "save")
		f.saved = c
		if f.saveFn != nil {
			return f.saveFn()
		}
		return nil
	}
	d.Apply = func(ctx context.Context, p plan.Plan, on func(apply.Event)) (apply.Result, error) {
		f.mu.Lock()
		f.calls = append(f.calls, "apply")
		f.mu.Unlock()
		if f.err != nil {
			return apply.Result{}, f.err
		}
		used := map[int]bool{}
		finished := func(a plan.Action, err error) {
			step := -1
			for i, pa := range p.Actions {
				if pa == a && !used[i] {
					step, used[i] = i, true
					break
				}
			}
			on(apply.Event{Action: a, Kind: apply.Finished, Step: step, Err: err})
		}
		if f.block {
			<-ctx.Done()
			a := p.Actions[0]
			finished(a, ctx.Err())
			return apply.Result{Failed: []apply.Failure{{Action: a, Err: ctx.Err()}}}, nil
		}
		if f.doneAll {
			f.result = apply.Result{Done: p.Actions}
		}
		for _, a := range f.result.Done {
			finished(a, nil)
		}
		for _, fl := range f.result.Failed {
			finished(fl.Action, fl.Err)
		}
		return f.result, nil
	}
	return d
}

func (f *fakes) order() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

func TestConfirmNoDoesNothing(t *testing.T) {
	d, st := removalState(t)
	f := &fakes{}
	d = f.deps(d)
	m := press(t, moveTo(t, newTestModel(t, d, st), "k9s"), "space", "s")
	if m.mode != modeConfirm {
		t.Fatalf("mode %v", m.mode)
	}
	nm, cmd := m.Update(key("n"))
	m = drive(t, nm.(Model), cmd)
	if m.mode != modeBrowse {
		t.Fatalf("n did not return: mode %v", m.mode)
	}
	if len(f.order()) != 0 {
		t.Fatalf("calls after n: %v", f.order())
	}
	if !m.dirty() || len(m.Removals().CLIs) != 1 {
		t.Fatal("draft lost after declining")
	}
	// esc also declines.
	m = pressDrive(t, press(t, m, "s"), "esc")
	if m.mode != modeBrowse || len(f.order()) != 0 {
		t.Fatalf("esc: mode %v calls %v", m.mode, f.order())
	}
}

func TestApplySavesThenRuns(t *testing.T) {
	d, st := removalState(t)
	k := mustV(t, "0.50.6")
	f := &fakes{doneAll: true}
	d = f.deps(d)
	observed := 0
	after := plan.State{CLIs: map[string]plan.CLIState{"kubectl": {Installed: []version.V{k}}}}
	d.Observe = func(context.Context, *config.Config) plan.State { observed++; return after }
	m := press(t, moveTo(t, newTestModel(t, d, st), "k9s"), "space", "s")
	m = pressDrive(t, m, "y")
	if got := f.order(); !reflect.DeepEqual(got, []string{"save", "apply"}) {
		t.Fatalf("calls %v, want save then apply", got)
	}
	if _, ok := f.saved.CLIs["k9s"]; ok || f.saved.CLIs["kubectl"].Kind != config.TrackLatest {
		t.Fatalf("saved %+v", f.saved.CLIs)
	}
	if m.mode != modeResult {
		t.Fatalf("mode %v, want result", m.mode)
	}
	v := plain(view(m))
	for _, want := range []string{"✓ installed kubectl 1.34.2", "✓ removed k9s 0.50.6", "✓ deactivated k9s", "5 changes"} {
		if !strings.Contains(v, want) {
			t.Fatalf("missing %q:\n%s", want, v)
		}
	}
	m = pressDrive(t, m, "enter")
	if m.mode != modeBrowse || observed != 1 {
		t.Fatalf("enter: mode %v, observed %d", m.mode, observed)
	}
	if m.dirty() || !reflect.DeepEqual(m.Removals(), plan.Removals{}) {
		t.Fatalf("baseline not reset: dirty %v removals %+v", m.dirty(), m.Removals())
	}
}

func TestProgressStreams(t *testing.T) {
	d, st := removalState(t) // kubectl: move aside, install, switch
	f := &fakes{doneAll: true}
	d = f.deps(d)
	m := press(t, newTestModel(t, d, st), "s")
	nm, cmd := m.Update(key("y"))
	m = nm.(Model)
	nm, cmd = m.Update(cmd()) // saved: starts the run
	m = nm.(Model)
	cmd = runStart(t, cmd)
	if m.mode != modeApplying {
		t.Fatalf("mode %v", m.mode)
	}
	nm, cmd = m.Update(cmd()) // first progress line
	m = nm.(Model)
	v := plain(view(m))
	if m.mode != modeApplying || !strings.Contains(v, "✓ /home/u/.local/bin/kubectl  moved aside") ||
		!strings.Contains(v, "· kubectl 1.34.2") || !strings.Contains(v, "1 of 3 done") {
		t.Fatalf("after one action, mode %v:\n%s", m.mode, v)
	}
	for range 2 {
		nm, cmd = m.Update(cmd())
		m = nm.(Model)
	}
	if v := plain(view(m)); !strings.Contains(v, "3 of 3 done") {
		t.Fatalf("counter:\n%s", v)
	}
	if m = drive(t, m, cmd); m.mode != modeResult {
		t.Fatalf("mode %v", m.mode)
	}
}

func TestFailuresShownOnResultScreen(t *testing.T) {
	d, st := removalState(t)
	f := &fakes{result: apply.Result{
		Done:   []plan.Action{{Kind: plan.MoveAside, Name: "kubectl", From: "/home/u/.local/bin/kubectl", To: "/home/u/.local/bin/kubectl.pre-kgear"}},
		Failed: []apply.Failure{{Action: plan.Action{Kind: plan.InstallCLI, Name: "kubectl", To: "1.34.2"}, Err: errors.New("checksum mismatch")}},
	}}
	d = f.deps(d)
	m := pressDrive(t, press(t, newTestModel(t, d, st), "s"), "y")
	v := plain(view(m))
	if m.mode != modeResult {
		t.Fatalf("mode %v", m.mode)
	}
	for _, want := range []string{"1 failed", "✗ installed kubectl 1.34.2: checksum mismatch"} {
		if !strings.Contains(v, want) {
			t.Fatalf("missing %q:\n%s", want, v)
		}
	}
}

func TestLockedShowsMessage(t *testing.T) {
	d, st := removalState(t)
	f := &fakes{err: apply.ErrLocked}
	d = f.deps(d)
	m := pressDrive(t, press(t, moveTo(t, newTestModel(t, d, st), "k9s"), "space", "s"), "y")
	if m.mode != modeBrowse {
		t.Fatalf("mode %v", m.mode)
	}
	v := plain(view(m))
	if !strings.Contains(v, "a sync is running, try again shortly") || !strings.Contains(v, "your selection is saved") {
		t.Fatalf("no lock message:\n%s", v)
	}
	// Nothing was done, so the removal is still pending for the next try.
	if len(m.Removals().CLIs) != 1 || m.dirty() {
		t.Fatalf("removals %+v dirty %v", m.Removals(), m.dirty())
	}
}

func TestSaveFailureDoesNotApply(t *testing.T) {
	d, st := removalState(t)
	f := &fakes{saveFn: func() error { return errors.New("read-only file system") }}
	d = f.deps(d)
	m := pressDrive(t, press(t, moveTo(t, newTestModel(t, d, st), "k9s"), "space", "s"), "y")
	if got := f.order(); !reflect.DeepEqual(got, []string{"save"}) {
		t.Fatalf("calls %v", got)
	}
	v := plain(view(m))
	if !strings.Contains(v, "read-only file system") || !strings.Contains(v, "nothing was changed") {
		t.Fatalf("save error not shown:\n%s", v)
	}
	if m = pressDrive(t, m, "enter"); !m.dirty() || len(m.Removals().CLIs) != 1 {
		t.Fatal("draft lost after a failed save")
	}
}

func TestCtrlCDuringApplyCancels(t *testing.T) {
	d, st := removalState(t)
	f := &fakes{block: true}
	d = f.deps(d)
	m := press(t, newTestModel(t, d, st), "s")
	nm, cmd := m.Update(key("y"))
	m = nm.(Model)
	nm, cmd = m.Update(cmd()) // saved: starts the run
	m = nm.(Model)
	cmd = runStart(t, cmd)
	if m.mode != modeApplying {
		t.Fatalf("mode %v", m.mode)
	}
	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()
	nm, qcmd := m.Update(key("ctrl+c"))
	m = nm.(Model)
	if qcmd != nil && isQuit(qcmd) {
		t.Fatal("ctrl+c during apply quit instead of cancelling")
	}
	select {
	case msg := <-done:
		nm, cmd = m.Update(msg)
		m = drive(t, nm.(Model), cmd)
	case <-time.After(5 * time.Second):
		t.Fatal("apply not cancelled")
	}
	if m.mode != modeResult || !strings.Contains(plain(view(m)), "cancelled") {
		t.Fatalf("mode %v:\n%s", m.mode, plain(view(m)))
	}
}

func TestTickDuringFirstObserveRechecks(t *testing.T) {
	d, st := kubectlInstalled(t)
	observed := 0
	d.Observe = func(context.Context, *config.Config) plan.State { observed++; return st }
	d.Catalog = testCatalog(t)
	m := update(t, New(d), tea.WindowSizeMsg{Width: 80, Height: 24})
	m = press(t, m, fmt.Sprint(tabCLIs+1))
	m = press(t, moveTo(t, m, "stern"), "space") // first Observe still running
	nm, cmd := m.Update(stateMsg{st: st})
	m = nm.(Model)
	if cmd == nil || !m.loading {
		t.Fatal("stern ticked during the first observe was not looked up")
	}
	drive(t, m, cmd)
	if observed != 1 {
		t.Fatalf("observed %d", observed)
	}
}

func TestFlowScreensFitWindow(t *testing.T) {
	d, st := talosState(t)
	for _, size := range [][2]int{{80, 24}, {60, 15}} {
		m := update(t, newTestModel(t, d, st), tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		for _, keys := range [][]string{{"enter"}, {"enter", "ctrl+p"}, {"p", "s"}} {
			mm := press(t, moveTo(t, m, "talosctl"), keys...)
			lines := strings.Split(view(mm), "\n")
			if len(lines) > size[1] {
				t.Fatalf("%v %v: %d lines", size, keys, len(lines))
			}
			for _, l := range lines {
				if w := lipgloss.Width(l); w > size[0] {
					t.Fatalf("%v %v: width %d: %q", size, keys, w, l)
				}
			}
		}
	}
}

func TestConfirmKeysNeverApply(t *testing.T) {
	for _, k := range []string{"enter", "space", "ctrl+c", "n", "esc", "q", "s"} {
		d, st := removalState(t)
		f := &fakes{doneAll: true}
		d = f.deps(d)
		m := press(t, moveTo(t, newTestModel(t, d, st), "k9s"), "space", "s")
		if m.mode != modeConfirm {
			t.Fatalf("%s: mode %v", k, m.mode)
		}
		nm, cmd := m.Update(key(k))
		if cmd != nil && !isQuit(cmd) {
			drive(t, nm.(Model), cmd)
		}
		if got := f.order(); len(got) != 0 {
			t.Fatalf("%s on the confirm screen called %v", k, got)
		}
	}
}

func TestCancelKeepsUnrunRemovals(t *testing.T) {
	d, st := removalState(t)
	f := &fakes{block: true}
	d = f.deps(d)
	m := press(t, moveTo(t, newTestModel(t, d, st), "k9s"), "space", "s")
	nm, cmd := m.Update(key("y"))
	m = nm.(Model)
	nm, cmd = m.Update(cmd()) // saved: starts the run
	m = nm.(Model)
	cmd = runStart(t, cmd)
	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()
	nm, _ = m.Update(key("ctrl+c"))
	m = nm.(Model)
	nm, cmd = m.Update(<-done)
	m = drive(t, nm.(Model), cmd)
	v := plain(view(press(t, m, "G")))
	all := plain(strings.Join(m.resultLines(), "\n"))
	for _, want := range []string{"Not run", "k9s 0.50.6", "k9s (unlink from the bin dir)"} {
		if !strings.Contains(all, want) {
			t.Fatalf("missing %q:\n%s\n---\n%s", want, all, v)
		}
	}
	m = pressDrive(t, m, "enter")
	if got := m.Removals().CLIs; !reflect.DeepEqual(got, []string{"k9s"}) {
		t.Fatalf("Removals().CLIs = %v, want k9s still pending", got)
	}
	if !strings.Contains(view(m), "removed on apply") {
		t.Fatalf("pending removal not shown:\n%s", plain(view(m)))
	}
}

func TestApplyErrorKeepsRemovals(t *testing.T) {
	d, st := removalState(t)
	f := &fakes{err: errors.New("bootstrap: no target")}
	d = f.deps(d)
	m := pressDrive(t, press(t, moveTo(t, newTestModel(t, d, st), "k9s"), "space", "s"), "y")
	if m.mode != modeResult || !strings.Contains(plain(view(m)), "no target") {
		t.Fatalf("mode %v:\n%s", m.mode, plain(view(m)))
	}
	m = pressDrive(t, m, "enter")
	if got := m.Removals().CLIs; !reflect.DeepEqual(got, []string{"k9s"}) {
		t.Fatalf("Removals().CLIs = %v", got)
	}
}

func TestCtrlCDuringSaveSkipsApply(t *testing.T) {
	d, st := removalState(t)
	f := &fakes{doneAll: true}
	d = f.deps(d)
	m := press(t, moveTo(t, newTestModel(t, d, st), "k9s"), "space", "s")
	nm, saveCmd := m.Update(key("y"))
	m = nm.(Model)
	nm, qcmd := m.Update(key("ctrl+c"))
	m = nm.(Model)
	if qcmd != nil && isQuit(qcmd) {
		t.Fatal("ctrl+c while saving quit")
	}
	nm, cmd := m.Update(saveCmd())
	m = drive(t, nm.(Model), cmd)
	if got := f.order(); !reflect.DeepEqual(got, []string{"save"}) {
		t.Fatalf("calls %v, want only save", got)
	}
	if m.mode != modeResult || !strings.Contains(plain(view(m)), "cancelled before applying; your selection is saved") {
		t.Fatalf("mode %v:\n%s", m.mode, plain(view(m)))
	}
	m = pressDrive(t, m, "enter")
	if len(m.Removals().CLIs) != 1 || m.dirty() {
		t.Fatalf("removals %+v dirty %v", m.Removals(), m.dirty())
	}
}

// r checks versions again: releases fetched for the picker must not survive it.
func TestRefreshClearsPickerVersionCache(t *testing.T) {
	d := Deps{
		Config: &config.Config{Version: 1, CLIs: map[string]config.Policy{}},
		Versions: func(context.Context, string) ([]version.V, error) {
			return []version.V{mustV(t, "1.0.0")}, nil
		},
	}
	m := newTestModel(t, d, plan.State{CLIs: map[string]plan.CLIState{}})
	m = update(t, m, versionsMsg{tool: "stern", vs: []version.V{mustV(t, "0.9.0")}})
	if len(m.versions["stern"]) != 1 {
		t.Fatalf("cache not filled: %v", m.versions)
	}
	m = press(t, m, "r")
	if len(m.versions) != 0 {
		t.Fatalf("r kept cached versions: %v", m.versions)
	}
	m = update(t, m, stateMsg{st: plan.State{CLIs: map[string]plan.CLIState{}}})
	m = press(t, moveTo(t, m, "stern"), "enter")
	if m.mode != modePicker || !m.pick.loading {
		t.Fatalf("picker did not fetch again: mode %v loading %v", m.mode, m.pick.loading)
	}
}

func TestResultMentionsTakeoverOnlyWhenNeeded(t *testing.T) {
	cases := []struct {
		name   string
		copies int
		path   bool
		want   string
	}{
		{"none", 0, false, ""},
		{"one", 1, false, "1 old copy still shadows managed tools: t shows how to remove it"},
		{"many", 3, false, "3 old copies still shadow managed tools: t shows how to remove them"},
		{"path only", 0, true, "managed tools are not first on PATH: t shows how to fix it"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d, st := removalState(t)
			f := &fakes{doneAll: true}
			d = f.deps(d)
			calls := 0
			d.Takeover = func(context.Context) (int, bool) { calls++; return c.copies, c.path }
			m := pressDrive(t, press(t, moveTo(t, newTestModel(t, d, st), "k9s"), "space", "s"), "y")
			if m.mode != modeResult || calls != 1 {
				t.Fatalf("mode %v, takeover called %d times", m.mode, calls)
			}
			v := plain(view(m))
			if c.want == "" {
				if strings.Contains(v, "takeover") {
					t.Fatalf("unexpected takeover line:\n%s", v)
				}
				return
			}
			if !strings.Contains(flat(v), c.want) {
				t.Fatalf("missing %q:\n%s", c.want, v)
			}
			lines := strings.Split(v, "\n")
			if len(lines) > 24 {
				t.Fatalf("%d lines, want at most 24", len(lines))
			}
			for _, l := range lines {
				if lipgloss.Width(l) > 80 {
					t.Fatalf("line wider than 80: %q", l)
				}
			}
		})
	}
}

// A failed apply offers no takeover on its result screen; Home's hint is
// asked for again instead of keeping the one from before.
func TestTakeoverNotOfferedWhenApplyFails(t *testing.T) {
	d, st := removalState(t)
	f := &fakes{err: errors.New("bootstrap: no target")}
	d = f.deps(d)
	calls := 0
	d.Takeover = func(context.Context) (int, bool) { calls++; return 2, false }
	m := pressDrive(t, press(t, moveTo(t, newTestModel(t, d, st), "k9s"), "space", "s"), "y")
	if v := plain(view(m)); strings.Contains(v, "old cop") || m.offersTakeover() {
		t.Fatalf("takeover offered after a failed apply:\n%s", v)
	}
	if calls != 1 || !m.tkHintKnown || m.tkHint.copies != 2 {
		t.Fatalf("Home's hint not refreshed: %d calls, %+v", calls, m.tkHint)
	}
}
