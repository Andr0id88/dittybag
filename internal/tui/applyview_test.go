package tui

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/Andr0id88/kgear/internal/apply"
	"github.com/Andr0id88/kgear/internal/doctor"
	"github.com/Andr0id88/kgear/internal/plan"
)

// applyPlan: kubectl and stern install and switch, a take-over, a k9s
// removal, a helm repo refresh and a krew plugin.
func applyPlan() plan.Plan {
	return plan.Plan{Actions: []plan.Action{
		{Kind: plan.InstallCLI, Name: "kubectl", To: "1.34.13"},                                                           // 0
		{Kind: plan.SwitchCLI, Name: "kubectl", From: "1.34.2", To: "1.34.13"},                                            // 1
		{Kind: plan.MoveAside, Name: "stern", From: "/home/u/.local/bin/stern", To: "/home/u/.local/bin/stern.pre-kgear"}, // 2
		{Kind: plan.InstallCLI, Name: "stern", To: "1.33.0"},                                                              // 3
		{Kind: plan.SwitchCLI, Name: "stern", To: "1.33.0"},                                                               // 4
		{Kind: plan.InstallCLI, Name: "yq", To: "4.48.1"},                                                                 // 5
		{Kind: plan.SwitchCLI, Name: "yq", To: "4.48.1"},                                                                  // 6
		{Kind: plan.RemoveCLI, Name: "k9s", To: "0.50.6"},                                                                 // 7
		{Kind: plan.HelmRepoUpdate},                                                                                       // 8
		{Kind: plan.KrewInstall, Name: "neat"},                                                                            // 9
	}}
}

// applyingModel is a model on the applying screen for p, as if Apply had
// just started.
func applyingModel(t *testing.T, p plan.Plan, w, h int) Model {
	t.Helper()
	d, st := kubectlInstalled(t)
	m := resize(t, newTestModel(t, d, st), w, h)
	m.runSeq++
	m.run = newRun(p, plan.Removals{})
	m.run.id = m.runSeq
	m.run.ch = make(chan tea.Msg)
	m.run.started = time.Unix(1000, 0)
	m.mode = modeApplying
	return m
}

// ev feeds one event for step i of the run's plan.
func ev(t *testing.T, m Model, kind apply.EventKind, i int, done, total int64, err error) Model {
	t.Helper()
	e := apply.Event{Action: m.run.plan.Actions[i], Kind: kind, Step: i, Done: done, Total: total, Err: err}
	if kind == apply.Progress {
		return update(t, m, applyFrameMsg{id: m.run.id, at: time.Unix(1000, 0), progress: []apply.Event{e}})
	}
	return update(t, m, runEventMsg{id: m.run.id, e: e})
}

// lineWith is the plain screen line holding s.
func lineWith(t *testing.T, m Model, s string) string {
	t.Helper()
	for _, l := range strings.Split(plain(view(m)), "\n") {
		if strings.Contains(l, s) {
			return l
		}
	}
	t.Fatalf("no line with %q:\n%s", s, plain(view(m)))
	return ""
}

func TestApplyRowStates(t *testing.T) {
	m := applyingModel(t, applyPlan(), 100, 30)
	m = ev(t, m, apply.Started, 0, 0, 0, nil)
	m = ev(t, m, apply.Progress, 0, 20_200_000, 48_000_000, nil)
	m = ev(t, m, apply.Started, 3, 0, 0, nil)
	m = ev(t, m, apply.Progress, 3, 12_300_000, -1, nil) // no Content-Length
	m = ev(t, m, apply.Started, 5, 0, 0, nil)
	v := plain(view(m))
	if !strings.Contains(v, "Applying 10 changes") {
		t.Fatalf("heading:\n%s", v)
	}
	// One row per tool: the install and its switch share it.
	if n := strings.Count(v, "kubectl 1.34.2 -> 1.34.13"); n != 1 {
		t.Fatalf("kubectl on %d rows:\n%s", n, v)
	}
	kc := lineWith(t, m, "kubectl 1.34.2 -> 1.34.13")
	for _, want := range []string{"42%", "20.2/48.0 MB", "█", "░"} {
		if !strings.Contains(kc, want) {
			t.Fatalf("kubectl row lacks %q: %q", want, kc)
		}
	}
	if st := lineWith(t, m, "stern 1.33.0"); !strings.Contains(st, "12.3 MB") || strings.Contains(st, "%") || strings.Contains(st, "█") {
		t.Fatalf("unknown total: %q", st)
	}
	if yq := lineWith(t, m, "yq 4.48.1"); !strings.Contains(yq, "downloading") {
		t.Fatalf("started without bytes: %q", yq)
	}
	if k9s := lineWith(t, m, "k9s 0.50.6"); !strings.Contains(k9s, "· k9s 0.50.6") || !strings.Contains(k9s, "remove") {
		t.Fatalf("pending: %q", k9s)
	}
	if o := lineWith(t, m, "of 10 done"); !strings.Contains(o, "0 of 10 done · 3 downloading · ") || !strings.Contains(o, "ctrl+c cancels") {
		t.Fatalf("overall: %q", o)
	}

	// The download ends: the row waits for its turn, activates, is done.
	m = ev(t, m, apply.Progress, 0, 48_000_000, 48_000_000, nil)
	if kc := lineWith(t, m, "kubectl 1.34.2"); !strings.Contains(kc, "downloaded") || strings.Contains(kc, "%") {
		t.Fatalf("downloaded: %q", kc)
	}
	m = ev(t, m, apply.Finished, 0, 0, 0, nil)
	if kc := lineWith(t, m, "kubectl 1.34.2"); !strings.Contains(kc, "activating") {
		t.Fatalf("installed: %q", kc)
	}
	m = ev(t, m, apply.Finished, 1, 0, 0, nil)
	if kc := lineWith(t, m, "kubectl 1.34.2"); !strings.Contains(kc, "✓ kubectl") || !strings.Contains(kc, "activated") {
		t.Fatalf("done: %q", kc)
	}
	// A late frame does not bring a finished row back.
	m = ev(t, m, apply.Progress, 0, 40_000_000, 48_000_000, nil)
	if kc := lineWith(t, m, "kubectl 1.34.2"); !strings.Contains(kc, "activated") {
		t.Fatalf("stale progress: %q", kc)
	}
	m = ev(t, m, apply.Finished, 2, 0, 0, nil)
	if l := lineWith(t, m, "/home/u/.local/bin/stern"); !strings.Contains(l, "✓") || !strings.Contains(l, "moved aside") {
		t.Fatalf("take-over row: %q", l)
	}

	// stern fails: its switch is skipped, the error is under the row.
	long := "fetch stern 1.33.0: checksum mismatch for stern_1.33.0_linux_amd64.tar.gz: want 0123456789abcdef got fedcba9876543210"
	m = ev(t, m, apply.Finished, 3, 0, 0, errors.New(long))
	m = ev(t, m, apply.Finished, 4, 0, 0, errors.New("skipped: install failed"))
	v = plain(view(m))
	if l := lineWith(t, m, "stern 1.33.0"); !strings.Contains(l, "✗ stern 1.33.0") || !strings.Contains(l, "failed") {
		t.Fatalf("failed row: %q", l)
	}
	if !strings.Contains(flat(v), "checksum mismatch") || strings.Contains(v, "skipped: install failed") {
		t.Fatalf("error under the row:\n%s", v)
	}
	// A refresh that changed nothing ends dim, as no change.
	m = ev(t, m, apply.Unchanged, 8, 0, 0, nil)
	if l := lineWith(t, m, "helm repos"); !strings.Contains(l, "✓ helm repos") || !strings.Contains(l, "no change") {
		t.Fatalf("unchanged: %q", l)
	}
	if o := lineWith(t, m, "of 10 done"); !strings.Contains(o, "  6 of 10 done · 1 downloading · ctrl+c cancels") {
		t.Fatalf("overall after progress: %q", o)
	}
	// Cancel: what never started will not run; the running row stays.
	m = update(t, m, key("ctrl+c"))
	if l := lineWith(t, m, "k9s 0.50.6"); !strings.Contains(l, "- k9s 0.50.6") || !strings.Contains(l, "not run") {
		t.Fatalf("not run: %q", l)
	}
	if l := lineWith(t, m, "yq 4.48.1"); strings.Contains(l, "not run") {
		t.Fatalf("running row marked not run: %q", l)
	}
	if o := lineWith(t, m, "of 10 done"); !strings.Contains(o, "cancelling") {
		t.Fatalf("overall while cancelling: %q", o)
	}
}

func TestByteFormatting(t *testing.T) {
	for _, c := range []struct {
		n    float64
		want string
	}{{0, "0.0 kB"}, {999, "1.0 kB"}, {512_300, "512.3 kB"}, {999_949, "999.9 kB"}, {1_000_000, "1.0 MB"}, {12_345_678, "12.3 MB"}} {
		if got := fmtBytes(c.n); got != c.want {
			t.Errorf("fmtBytes(%v) = %q, want %q", c.n, got, c.want)
		}
	}
	if got := fmtBytesOf(12_300_000, 48_000_000); got != "12.3/48.0 MB" {
		t.Errorf("MB pair %q", got)
	}
	if got := fmtBytesOf(120_000, 900_000); got != "120.0/900.0 kB" {
		t.Errorf("kB pair %q", got)
	}
	for d, want := range map[time.Duration]string{1234 * time.Millisecond: "1.2s", 12400 * time.Millisecond: "12s", 75 * time.Second: "1m15s"} {
		if got := fmtDuration(d); got != want {
			t.Errorf("fmtDuration(%v) = %q, want %q", d, got, want)
		}
	}
}

// Progress is coalesced: each frame carries the latest event per step.
func TestProgressCoalesced(t *testing.T) {
	var b progressBuf
	for i := range 1000 {
		b.put(apply.Event{Kind: apply.Progress, Step: 0, Done: int64(i), Total: 1000})
		if i%2 == 0 {
			b.put(apply.Event{Kind: apply.Progress, Step: 3, Done: int64(i), Total: -1})
		}
	}
	got := b.take()
	if len(got) != 2 || got[0].Step != 0 || got[0].Done != 999 || got[1].Step != 3 || got[1].Done != 998 {
		t.Fatalf("take = %+v", got)
	}
	if again := b.take(); len(again) != 0 {
		t.Fatalf("second take = %+v", again)
	}
	if m := New(Deps{}); m.frameEvery != 100*time.Millisecond {
		t.Fatalf("frames every %v, want 100ms (10 a second)", m.frameEvery)
	}
}

// The speed is the sum over the downloads, averaged over about a second,
// and only shown while something downloads.
func TestDownloadSpeed(t *testing.T) {
	p := applyPlan()
	m := applyingModel(t, p, 100, 30)
	t0 := time.Unix(2000, 0)
	frame := func(at time.Duration, a, b int64) {
		m = update(t, m, applyFrameMsg{id: m.run.id, at: t0.Add(at), progress: []apply.Event{
			{Action: p.Actions[0], Kind: apply.Progress, Step: 0, Done: a, Total: 50_000_000},
			{Action: p.Actions[3], Kind: apply.Progress, Step: 3, Done: b, Total: -1},
		}})
	}
	frame(0, 0, 0)
	frame(500*time.Millisecond, 4_000_000, 1_000_000)
	frame(time.Second, 10_000_000, 4_200_000)
	if o := lineWith(t, m, "of 10 done"); !strings.Contains(o, "2 downloading · 14.2 MB/s") {
		t.Fatalf("speed: %q", o)
	}
	// Older samples drop out of the window.
	frame(2*time.Second, 11_000_000, 4_200_000)
	if o := lineWith(t, m, "of 10 done"); !strings.Contains(o, "1.0 MB/s") {
		t.Fatalf("smoothed speed: %q", o)
	}
	m = ev(t, m, apply.Finished, 0, 0, 0, errors.New("boom"))
	m = ev(t, m, apply.Finished, 3, 0, 0, errors.New("boom"))
	if o := lineWith(t, m, "of 10 done"); strings.Contains(o, "/s") || strings.Contains(o, "downloading") {
		t.Fatalf("speed without downloads: %q", o)
	}
	// A frame of an older run changes nothing.
	old := m
	m = update(t, m, applyFrameMsg{id: m.run.id - 1, at: t0, progress: []apply.Event{{Kind: apply.Progress, Step: 5, Done: 1, Total: 2}}})
	if m.run.steps[5].bytes != old.run.steps[5].bytes {
		t.Fatal("stale frame applied")
	}
}

// longPlan installs n tools.
func longPlan(n int) plan.Plan {
	var p plan.Plan
	for i := range n {
		name := fmt.Sprintf("tool%02d", i)
		p.Actions = append(p.Actions,
			plan.Action{Kind: plan.InstallCLI, Name: name, To: "1.0.0"},
			plan.Action{Kind: plan.SwitchCLI, Name: name, To: "1.0.0"})
	}
	return p
}

// A plan longer than the window follows the work; scrolling by hand
// pauses that until G.
func TestLongPlanFollowsProgress(t *testing.T) {
	m := applyingModel(t, longPlan(60), 80, 24)
	if !strings.Contains(plain(view(m)), "tool00") || strings.Contains(plain(view(m)), "tool29") {
		t.Fatalf("start:\n%s", plain(view(m)))
	}
	finish := func(from, to int) {
		for i := from; i < to; i++ {
			m = ev(t, m, apply.Finished, 2*i, 0, 0, nil)
			m = ev(t, m, apply.Finished, 2*i+1, 0, 0, nil)
		}
	}
	finish(0, 20)
	m = ev(t, m, apply.Started, 40, 0, 0, nil)
	m = ev(t, m, apply.Progress, 40, 10, 100, nil)
	v := plain(view(m))
	if !strings.Contains(v, "tool20") || !strings.Contains(v, "10%") || strings.Contains(v, "tool05") {
		t.Fatalf("running row not followed:\n%s", v)
	}
	// k scrolls up and stays there while the run goes on.
	m = press(t, m, "k", "k", "k")
	if m.run.follow {
		t.Fatal("k kept following")
	}
	finish(20, 25)
	if v := plain(view(m)); !strings.Contains(v, "tool16") || strings.Contains(v, "tool15") || strings.Contains(v, "tool35") {
		t.Fatalf("manual scroll lost:\n%s", v)
	}
	// G follows again.
	m = press(t, m, "G")
	if v := plain(view(m)); !m.run.follow || !strings.Contains(v, "tool25") || strings.Contains(v, "tool17") {
		t.Fatalf("G:\n%s", v)
	}
	// The wheel scrolls too; end follows again.
	m = update(t, m, tea.MouseWheelMsg{Button: tea.MouseWheelUp})
	if m.run.follow || !strings.Contains(plain(view(m)), "tool21") {
		t.Fatalf("wheel kept following:\n%s", plain(view(m)))
	}
	if m = press(t, m, "end"); !m.run.follow {
		t.Fatal("end did not follow again")
	}
}

// After the last event the result screen shows the duration, the
// failures and what did not run.
func TestResultShowsDuration(t *testing.T) {
	d, st := removalState(t)
	f := &fakes{result: apply.Result{
		Done:   []plan.Action{{Kind: plan.MoveAside, Name: "kubectl", From: "/home/u/.local/bin/kubectl", To: "/home/u/.local/bin/kubectl.pre-kgear"}},
		Failed: []apply.Failure{{Action: plan.Action{Kind: plan.InstallCLI, Name: "kubectl", To: "1.34.2"}, Err: errors.New("checksum mismatch")}},
	}}
	d = f.deps(d)
	m := press(t, newTestModel(t, d, st), "s")
	clock := time.Unix(5000, 0)
	m.now = func() time.Time { return clock }
	nm, cmd := m.Update(key("y"))
	m = nm.(Model)
	nm, cmd = m.Update(cmd()) // saved: the run starts now
	m = nm.(Model)
	clock = clock.Add(12 * time.Second)
	m = drive(t, m, cmd)
	v := plain(view(m))
	for _, want := range []string{"Done in 12s: 1 change, 1 failed", "✗ installed kubectl 1.34.2: checksum mismatch", "Not run", "kubectl 1.34.2 (make active)"} {
		if !strings.Contains(v, want) {
			t.Fatalf("missing %q:\n%s", want, v)
		}
	}
}

func TestConfirmMentionsParallelDownloads(t *testing.T) {
	d, st := removalState(t) // one install
	m := press(t, newTestModel(t, d, st), "s")
	if strings.Contains(plain(view(m)), "at a time") {
		t.Fatalf("hint with one install:\n%s", plain(view(m)))
	}
	m.run.plan = longPlan(2)
	if !strings.Contains(plain(view(m)), "downloads run 3 at a time") {
		t.Fatalf("no hint with two installs:\n%s", plain(view(m)))
	}
}

// The applying screen fits every size in every state.
func TestApplyingFitsWindow(t *testing.T) {
	long := errors.New(strings.Repeat("a very long error about a download that went wrong ", 6))
	states := map[string]func(t *testing.T, m Model) Model{
		"start": func(t *testing.T, m Model) Model { return m },
		"downloading": func(t *testing.T, m Model) Model {
			m = ev(t, m, apply.Progress, 0, 20_000_000, 48_000_000, nil)
			return ev(t, m, apply.Progress, 3, 2_000, -1, nil)
		},
		"failed": func(t *testing.T, m Model) Model { return ev(t, m, apply.Finished, 0, 0, 0, long) },
		"cancelled": func(t *testing.T, m Model) Model {
			return update(t, ev(t, m, apply.Progress, 0, 1, 2, nil), key("ctrl+c"))
		},
		"long": func(t *testing.T, m Model) Model {
			m.run = newRun(longPlan(40), plan.Removals{})
			m.run.id, m.run.ch = m.runSeq, make(chan tea.Msg)
			return ev(t, m, apply.Progress, 30, 5, 10, nil)
		},
	}
	for _, size := range [][2]int{{60, 15}, {80, 24}, {120, 30}} {
		for name, setup := range states {
			m := setup(t, applyingModel(t, applyPlan(), size[0], size[1]))
			lines := m.screenLines()
			if len(lines) != size[1] {
				t.Fatalf("%v %s: %d lines", size, name, len(lines))
			}
			for _, l := range lines {
				if w := lipgloss.Width(l); w > size[0] {
					t.Fatalf("%v %s: width %d: %q", size, name, w, plain(l))
				}
			}
			tail := "ctrl+c cancels"
			if name == "cancelled" {
				tail = "ctrl+c again quits now"
			}
			if v := plain(strings.Join(lines, "\n")); !strings.Contains(v, tail) {
				t.Fatalf("%v %s: overall line clipped, no %q:\n%s", size, name, tail, v)
			}
		}
	}
}

// Passing over the Health tab does not ask the cluster; staying does.
func TestHealthDebounce(t *testing.T) {
	f := &healthFakes{checks: sampleChecks()}
	d, st := kubectlInstalled(t)
	m := newTestModel(t, f.deps(d), st)
	m = drive(t, m, m.Init())
	clusterCalls := func() int {
		f.mu.Lock()
		defer f.mu.Unlock()
		n := 0
		for _, s := range f.scopes {
			if s == doctor.Cluster {
				n++
			}
		}
		return n
	}
	if d := New(Deps{}).healthDelay; d != 500*time.Millisecond {
		t.Fatalf("delay %v", d)
	}
	// Tab through: the timer fires after Health was left.
	m, wait := pressCmd(t, press(t, m, fmt.Sprint(tabPlugins+1)), "tab")
	if m.tab != tabHealth || wait == nil {
		t.Fatalf("tab %d", m.tab)
	}
	m, next := pressCmd(t, m, "tab")
	m = drive(t, m, tea.Batch(wait, next))
	if n := clusterCalls(); n != 0 || m.health.clusterAsked {
		t.Fatalf("tab-through asked the cluster %d times", n)
	}
	// Back and away again before the timer: still nothing.
	m, wait = pressCmd(t, m, fmt.Sprint(tabHealth+1))
	m = press(t, m, fmt.Sprint(tabCLIs+1))
	m, wait2 := pressCmd(t, m, fmt.Sprint(tabHealth+1))
	m = drive(t, press(t, m, fmt.Sprint(tabKrew+1)), tea.Batch(wait, wait2))
	if n := clusterCalls(); n != 0 {
		t.Fatalf("quick visits asked the cluster %d times", n)
	}
	// Staying asks once.
	m = pressDrive(t, m, fmt.Sprint(tabHealth+1))
	if n := clusterCalls(); n != 1 || !m.health.clusterAsked {
		t.Fatalf("staying: %d cluster calls", n)
	}
	m = pressDrive(t, pressDrive(t, m, fmt.Sprint(tabCLIs+1)), fmt.Sprint(tabHealth+1))
	if n := clusterCalls(); n != 1 {
		t.Fatalf("second visit: %d cluster calls", n)
	}
	// r on Health runs at once, without a timer.
	m2 := newTestModel(t, f.deps(d), st)
	m2.healthDelay = time.Hour
	m2, _ = pressCmd(t, m2, fmt.Sprint(tabHealth+1))
	m2, cmd := pressCmd(t, m2, "r")
	done := make(chan struct{})
	go func() { drive(t, m2, cmd); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("r waited for the timer")
	}
	if n := clusterCalls(); n != 2 {
		t.Fatalf("r on Health: %d cluster calls", n)
	}
}

// Once cancelled, a download that is aborting no longer shows as
// downloading, and a tool whose install finished but whose switch did not
// run says so.
func TestApplyCancelRows(t *testing.T) {
	m := applyingModel(t, applyPlan(), 100, 30)
	m = ev(t, m, apply.Started, 0, 0, 0, nil)
	m = ev(t, m, apply.Progress, 0, 20_000_000, 48_000_000, nil)
	m = ev(t, m, apply.Finished, 0, 0, 0, nil) // kubectl installed, switch pending
	m = ev(t, m, apply.Started, 5, 0, 0, nil)
	m = ev(t, m, apply.Progress, 5, 1_000_000, 8_000_000, nil) // yq downloading
	m = update(t, m, key("ctrl+c"))
	if l := lineWith(t, m, "yq 4.48.1"); !strings.Contains(l, "cancelling") || strings.Contains(l, "%") || strings.Contains(l, "█") {
		t.Fatalf("aborting download: %q", l)
	}
	if l := lineWith(t, m, "kubectl 1.34.2"); !strings.Contains(l, "installed, not activated") || strings.Contains(l, "not run") {
		t.Fatalf("installed, switch not run: %q", l)
	}
	if o := lineWith(t, m, "of 10 done"); strings.Contains(o, "downloading") {
		t.Fatalf("overall counts aborting downloads: %q", o)
	}
}

// The cancel hint is never cut off, however much else the overall line
// has to say.
func TestOverallLineKeepsCancelHint(t *testing.T) {
	for _, w := range []int{60, 80, 120} {
		m := applyingModel(t, longPlan(40), w, 24)
		for i := 0; i < 12; i += 2 {
			m = ev(t, m, apply.Started, i, 0, 0, nil)
			m = ev(t, m, apply.Progress, i, 5_000_000, 50_000_000, nil)
		}
		m.run.samples = []sample{{time.Unix(1000, 0), 0}, {time.Unix(1001, 0), 123_456_789}}
		if o := lineWith(t, m, "ctrl+c cancels"); lipgloss.Width(o) > w {
			t.Fatalf("%d: %q", w, o)
		}
		m = update(t, m, key("ctrl+c"))
		if o := lineWith(t, m, "ctrl+c again quits now"); lipgloss.Width(o) > w {
			t.Fatalf("%d cancelling: %q", w, o)
		}
	}
}

// An action that ran and changed nothing is not listed as not run.
func TestNotRunSkipsUnchanged(t *testing.T) {
	p := plan.Plan{Actions: []plan.Action{{Kind: plan.HelmRepoUpdate}, {Kind: plan.KrewInstall, Name: "neat"}}}
	r := newRun(p, plan.Removals{})
	r.event(apply.Event{Action: p.Actions[0], Kind: apply.Unchanged, Step: 0})
	if got := r.notRun(); len(got) != 1 || got[0] != p.Actions[1] {
		t.Fatalf("not run: %v", got)
	}
}
