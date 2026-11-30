package tui

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/Andr0id88/dittybag/internal/apply"
	"github.com/Andr0id88/dittybag/internal/config"
	"github.com/Andr0id88/dittybag/internal/doctor"
	"github.com/Andr0id88/dittybag/internal/plan"
)

// healthFakes stands in for doctor, the crontab and takeover.
type healthFakes struct {
	mu          sync.Mutex
	checks      []doctor.Check
	err         error
	doctorCalls int

	cron       []string // the dittybag lines in the crontab
	cronErr    error
	cronReads  int
	bin        string
	binErr     error
	installed  []string
	removed    int
	installErr error

	plan      string
	planErr   error
	planCalls int
}

const cronTestLine = "10 11 * * 1-5 /opt/dittybag sync # dittybag"

func sampleChecks() []doctor.Check {
	return []doctor.Check{
		{Name: "config", Status: doctor.OK, Detail: "config loaded"},
		{Name: "path-bin", Status: doctor.FAIL, Detail: "/home/you/.local/bin is not on PATH", Fix: `add to ~/.bashrc: export PATH="$HOME/.local/bin:$PATH"`},
		{Name: "shadowed", Status: doctor.WARN, Detail: "shadowed by /usr/local/bin/kubectl", Fix: "run dittybag takeover"},
		{Name: "cron", Status: doctor.WARN, Detail: "no dittybag line in crontab", Fix: "run dittybag cron install"},
		{Name: "last-sync", Status: doctor.OK, Detail: "last sync 2026-11-30 11:10"},
		{Name: "kube-skew", Status: doctor.UNREACHABLE, Detail: "context deadline exceeded"},
		{Name: "unmanaged", Status: doctor.OK, Detail: "no unmanaged files in the way"},
	}
}

func (f *healthFakes) deps(d Deps) Deps {
	d.Doctor = func(context.Context) ([]doctor.Check, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.doctorCalls++
		return append([]doctor.Check(nil), f.checks...), f.err
	}
	d.CronStatus = func(context.Context) ([]string, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.cronReads++
		return append([]string(nil), f.cron...), f.cronErr
	}
	d.CronBinary = func() (string, error) { return f.bin, f.binErr }
	d.CronInstall = func(_ context.Context, bin string) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.installErr != nil {
			return f.installErr
		}
		f.installed = append(f.installed, bin)
		f.cron = []string{"10 11 * * 1-5 " + bin + " sync # dittybag"}
		return nil
	}
	d.CronRemove = func(context.Context) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.removed++
		f.cron = nil
		return nil
	}
	d.TakeoverPlan = func(context.Context) (string, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.planCalls++
		return f.plan, f.planErr
	}
	d.Observe = nil
	return d
}

// healthModel is kubectlInstalled with the fakes, every async load done,
// on the Health tab.
func healthModel(t *testing.T, f *healthFakes) Model {
	t.Helper()
	d, st := kubectlInstalled(t)
	m := newTestModel(t, f.deps(d), st)
	m = drive(t, m, m.Init())
	return press(t, m, fmt.Sprint(tabHealth+1))
}

func healthNames(m Model) []string {
	var out []string
	for _, r := range m.visibleRows() {
		out = append(out, r.name)
	}
	return out
}

func TestHealthRowsOrderAndBadge(t *testing.T) {
	f := &healthFakes{checks: sampleChecks()}
	m := healthModel(t, f)
	if m.tab != tabHealth {
		t.Fatalf("tab %d", m.tab)
	}
	want := []string{"cron", "path-bin", "shadowed", "kube-skew", "config", "last-sync", "unmanaged"}
	if got := healthNames(m); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("rows %v, want %v", got, want)
	}
	v := plain(view(m))
	// FAIL + WARN (cron, shadowed) + UNREACHABLE.
	if !strings.Contains(strings.Split(v, "\n")[1], "Health 4") {
		t.Fatalf("badge:\n%s", v)
	}
	for _, want := range []string{"NEEDS ATTENTION", "UNREACHABLE", "context deadline exceeded", "off"} {
		if !strings.Contains(v, want) {
			t.Fatalf("missing %q:\n%s", want, v)
		}
	}
	// All OK: no number.
	f2 := &healthFakes{checks: []doctor.Check{{Name: "config", Status: doctor.OK, Detail: "config loaded"}}, cron: []string{cronTestLine}}
	m = healthModel(t, f2)
	if l := strings.Split(plain(view(m)), "\n")[1]; !strings.Contains(l, "Health") || strings.Contains(l, "Health 0") || strings.Contains(l, "Health …") {
		t.Fatalf("all ok tab label %q", l)
	}
	if x, _ := healthPos(t, m, "cron"); x == 0 {
		t.Fatal("no cron row")
	}
	if !strings.Contains(plain(view(m)), "on (10 11 * * 1-5)") {
		t.Fatalf("cron row without schedule:\n%s", plain(view(m)))
	}
}

func TestHealthLoadingAndError(t *testing.T) {
	f := &healthFakes{checks: sampleChecks()}
	d, st := kubectlInstalled(t)
	m := newTestModel(t, f.deps(d), st)
	m = press(t, m, fmt.Sprint(tabHealth+1))
	v := plain(view(m))
	if !strings.Contains(strings.Split(v, "\n")[1], "Health …") || !strings.Contains(v, "running health checks") {
		t.Fatalf("loading:\n%s", v)
	}
	// An error is shown in the body; the cron row stays.
	f.err = errors.New("doctor exploded")
	m = drive(t, m, m.Init())
	v = plain(view(m))
	if !strings.Contains(v, "doctor exploded") || len(m.visibleRows()) != 1 || m.visibleRows()[0].name != "cron" {
		t.Fatalf("error:\n%s", v)
	}
	// No checks and no error is an error too, never an empty list.
	f.err = nil
	f.checks = nil
	m = pressDrive(t, m, "r")
	if v := plain(view(m)); !strings.Contains(v, "no checks") {
		t.Fatalf("empty result:\n%s", v)
	}
}

func TestHealthStaleRunIgnored(t *testing.T) {
	f := &healthFakes{checks: sampleChecks()}
	m := healthModel(t, f)
	old := m.health.seq
	m, _ = pressCmd(t, m, "r")
	if m.health.seq == old || !m.health.loading {
		t.Fatalf("r did not start a run: seq %d loading %v", m.health.seq, m.health.loading)
	}
	m = update(t, m, doctorMsg{seq: old, checks: []doctor.Check{{Name: "stale", Status: doctor.FAIL}}})
	for _, n := range healthNames(m) {
		if n == "stale" {
			t.Fatal("a stale run overwrote a newer one")
		}
	}
	if !m.health.loading {
		t.Fatal("stale result ended the newer run")
	}
	m = update(t, m, doctorMsg{seq: m.health.seq, checks: []doctor.Check{{Name: "fresh", Status: doctor.OK}}})
	if got := healthNames(m); len(got) != 2 || got[1] != "fresh" || m.health.loading {
		t.Fatalf("rows %v loading %v", got, m.health.loading)
	}
}

func TestHealthRowsNotToggleable(t *testing.T) {
	f := &healthFakes{checks: sampleChecks()}
	m := healthModel(t, f)
	before := selOf(m)
	for _, k := range []string{"space", "x", "A", "N", "u", "p"} {
		m = press(t, moveTo(t, m, "shadowed"), k)
		if !reflect.DeepEqual(selOf(m), before) || len(m.undo) != 0 || m.mode != modeBrowse {
			t.Fatalf("%s changed something on the Health tab", k)
		}
	}
	// A click on the marker does not toggle either.
	x, y := healthPos(t, m, "path-bin")
	m = update(t, m, click(x-2, y))
	if r, _ := m.currentRow(); r.name != "path-bin" || len(m.undo) != 0 {
		t.Fatalf("marker click: row %s undo %d", r.name, len(m.undo))
	}
	bar := keyBar(m)
	for _, no := range []string{"space", "tick", "policy"} {
		if strings.Contains(bar, no) {
			t.Fatalf("key bar %q offers %q", bar, no)
		}
	}
	if !strings.Contains(bar, "r ") || !strings.Contains(bar, "c copy") {
		t.Fatalf("key bar %q", bar)
	}
}

// healthPos is where a Health row's name is drawn.
func healthPos(t *testing.T, m Model, name string) (x, y int) {
	t.Helper()
	for i, l := range strings.Split(plain(view(m)), "\n") {
		for _, g := range []string{"✓ ", "! ", "✗ ", "? ", "○ "} {
			if j := strings.Index(l, g+name+" "); j >= 0 {
				return len([]rune(l[:j])) + 2, i
			}
		}
	}
	t.Fatalf("row %s not on screen:\n%s", name, plain(view(m)))
	return 0, 0
}

// r on the Health tab re-runs only the checks; elsewhere it also checks
// versions as before.
func TestHealthRecheck(t *testing.T) {
	f := &healthFakes{checks: sampleChecks()}
	d, st := kubectlInstalled(t)
	d = f.deps(d)
	observes := 0
	d.Observe = func(context.Context, *config.Config) plan.State { observes++; return st }
	m := newTestModel(t, d, st)
	m = drive(t, m, m.Init())
	f.mu.Lock()
	calls, obs := f.doctorCalls, observes
	f.mu.Unlock()
	if calls != 1 || obs != 1 {
		t.Fatalf("start: doctor %d observe %d", calls, obs)
	}
	m = pressDrive(t, press(t, m, fmt.Sprint(tabHealth+1)), "r")
	if f.doctorCalls != 2 || observes != 1 {
		t.Fatalf("r on Health: doctor %d observe %d", f.doctorCalls, observes)
	}
	_ = pressDrive(t, press(t, m, "1"), "r")
	if f.doctorCalls != 3 || observes != 2 {
		t.Fatalf("r on CLIs: doctor %d observe %d", f.doctorCalls, observes)
	}
}

func TestHealthCopyFixOrDetail(t *testing.T) {
	f := &healthFakes{checks: sampleChecks()}
	m := healthModel(t, f)
	_, cmd := pressCmd(t, moveTo(t, m, "path-bin"), "c")
	if got := clipboardText(t, cmd); got != `add to ~/.bashrc: export PATH="$HOME/.local/bin:$PATH"` {
		t.Fatalf("copied %q", got)
	}
	_, cmd = pressCmd(t, moveTo(t, m, "kube-skew"), "c")
	if got := clipboardText(t, cmd); got != "context deadline exceeded" {
		t.Fatalf("copied %q", got)
	}
}

func TestHealthDetailsPane(t *testing.T) {
	f := &healthFakes{checks: sampleChecks()}
	m := resize(t, healthModel(t, f), 120, 30)
	m = moveTo(t, m, "path-bin")
	l := m.layout()
	if l.details.w == 0 {
		t.Fatal("no pane at 120 columns")
	}
	var pane []string
	for _, ln := range strings.Split(plain(view(m)), "\n") {
		if r := []rune(ln); len(r) >= l.details.x+l.details.w {
			pane = append(pane, string(r[l.details.x:l.details.x+l.details.w]))
		}
	}
	p := flat(strings.Join(pane, "\n"))
	for _, want := range []string{"path-bin", "FAIL", "/home/you/.local/bin is not on PATH", "fix", `export PATH="$HOME/.local/bin:$PATH"`} {
		if !strings.Contains(p, want) {
			t.Fatalf("pane missing %q:\n%s", want, plain(view(m)))
		}
	}
	// The overlay on a narrow screen shows the same.
	m = press(t, resize(t, m, 80, 24), "i")
	if v := flat(view(m)); m.mode != modeDetails || !strings.Contains(v, `export PATH="$HOME/.local/bin:$PATH"`) {
		t.Fatalf("overlay:\n%s", plain(view(m)))
	}
}

func TestCronInstallFlow(t *testing.T) {
	f := &healthFakes{checks: sampleChecks(), bin: "/opt/dittybag"}
	m := healthModel(t, f)
	if head := plain(strings.Split(view(m), "\n")[0]); !strings.Contains(head, "cron off") {
		t.Fatalf("header %q", head)
	}
	m = press(t, moveTo(t, m, "cron"), "enter")
	v := plain(view(m))
	if m.mode != modeCron || !strings.Contains(flat(v), cronTestLine) || !strings.Contains(v, "Install the cron line? [y/N]") {
		t.Fatalf("confirm:\n%s", v)
	}
	// Anything but y goes back without writing.
	m = press(t, m, "n")
	if m.mode != modeBrowse || len(f.installed) != 0 {
		t.Fatalf("n: mode %v installed %v", m.mode, f.installed)
	}
	calls := f.doctorCalls
	m = pressDrive(t, press(t, m, "enter"), "y")
	if len(f.installed) != 1 || f.installed[0] != "/opt/dittybag" {
		t.Fatalf("installed %v", f.installed)
	}
	if f.doctorCalls != calls+1 {
		t.Fatalf("doctor not re-run after the cron change")
	}
	v = plain(view(m))
	if head := strings.Split(v, "\n")[0]; !strings.Contains(head, "cron on") {
		t.Fatalf("header after install %q", head)
	}
	if !strings.Contains(v, "on (10 11 * * 1-5)") || !strings.Contains(v, "cron installed") {
		t.Fatalf("after install:\n%s", v)
	}
}

func TestCronRemoveFlow(t *testing.T) {
	f := &healthFakes{checks: sampleChecks(), cron: []string{cronTestLine}}
	m := healthModel(t, f)
	m = press(t, moveTo(t, m, "cron"), "enter")
	v := plain(view(m))
	if m.mode != modeCron || !strings.Contains(flat(v), cronTestLine) || !strings.Contains(v, "Remove the cron line? [y/N]") {
		t.Fatalf("confirm:\n%s", v)
	}
	m = pressDrive(t, m, "y")
	if f.removed != 1 {
		t.Fatalf("removed %d times", f.removed)
	}
	if head := plain(strings.Split(view(m), "\n")[0]); !strings.Contains(head, "cron off") {
		t.Fatalf("header after remove %q", head)
	}
}

func TestCronRefusesTemporaryBuild(t *testing.T) {
	msg := "/home/you/.cache/go-build/x/dittybag is a temporary build; a cron entry for it would break. Install dittybag first (install.sh) and run cron install from there"
	f := &healthFakes{checks: sampleChecks(), binErr: errors.New(msg)}
	m := healthModel(t, f)
	m = press(t, moveTo(t, m, "cron"), "enter")
	v := flat(view(m))
	if !strings.Contains(v, msg) || strings.Contains(v, "[y/N]") {
		t.Fatalf("refusal:\n%s", plain(view(m)))
	}
	m = pressDrive(t, m, "y")
	if len(f.installed) != 0 || m.mode != modeBrowse {
		t.Fatalf("y after the refusal: installed %v mode %v", f.installed, m.mode)
	}
}

func TestCronInstallErrorShown(t *testing.T) {
	f := &healthFakes{checks: sampleChecks(), bin: "/opt/dittybag", installErr: errors.New("write crontab: permission denied")}
	m := healthModel(t, f)
	m = pressDrive(t, press(t, moveTo(t, m, "cron"), "enter"), "y")
	if v := plain(view(m)); !strings.Contains(v, "permission denied") {
		t.Fatalf("error not shown:\n%s", v)
	}
}

const sampleBlock = `# dittybag manages these now; remove the old copies so they stop shadowing it.

# 1. Manual installs
sudo rm /usr/local/bin/kubectl /usr/local/bin/helm

# 2. Package-managed copies
sudo dnf remove kubernetes-client

# Afterwards, ` + "`dittybag doctor`" + ` should show no shadowed binaries.
`

// resultWithCopies applies a removal and lands on the result screen with
// two shadowing copies.
func resultWithCopies(t *testing.T, f *healthFakes) Model {
	t.Helper()
	d, st := removalState(t)
	ff := &fakes{doneAll: true}
	d = f.deps(ff.deps(d))
	d.Takeover = func(context.Context) (int, bool) { return 2, false }
	m := newTestModel(t, d, st)
	m = drive(t, m, m.Init())
	return pressDrive(t, press(t, moveTo(t, m, "k9s"), "space", "s"), "y")
}

func TestTakeoverScreenFromResult(t *testing.T) {
	f := &healthFakes{checks: sampleChecks(), plan: sampleBlock}
	m := resultWithCopies(t, f)
	v := plain(view(m))
	if m.mode != modeResult || !strings.Contains(flat(v), "t shows how to remove them") || !strings.Contains(keyBar(m), "t ") {
		t.Fatalf("result:\n%s", v)
	}
	// Loading while the owners are probed.
	m, cmd := pressCmd(t, m, "t")
	if m.mode != modeTakeover || !m.tk.loading || !strings.Contains(plain(view(m)), "checking who installed") {
		t.Fatalf("loading:\n%s", plain(view(m)))
	}
	m = drive(t, m, cmd)
	v = plain(view(m))
	for _, want := range []string{"sudo rm /usr/local/bin/kubectl /usr/local/bin/helm", "sudo dnf remove kubernetes-client", "never runs"} {
		if !strings.Contains(v, want) {
			t.Fatalf("missing %q:\n%s", want, v)
		}
	}
	_, cmd = pressCmd(t, m, "c")
	if got := clipboardText(t, cmd); got != sampleBlock {
		t.Fatalf("copied %q", got)
	}
	if m = press(t, m, "esc"); m.mode != modeResult {
		t.Fatalf("esc went to %v", m.mode)
	}
}

func TestTakeoverScreenErrorAndEmpty(t *testing.T) {
	f := &healthFakes{checks: sampleChecks(), planErr: errors.New("read store: permission denied")}
	m := pressDrive(t, resultWithCopies(t, f), "t")
	if v := plain(view(m)); !strings.Contains(v, "permission denied") {
		t.Fatalf("error:\n%s", v)
	}
	_, cmd := pressCmd(t, m, "c")
	if clipboardText(t, cmd) != "" {
		t.Fatal("c copied an error")
	}
	f.planErr = nil
	f.plan = "Nothing to take over: every managed tool already resolves to /home/you/.local/bin.\n"
	m = pressDrive(t, press(t, m, "esc"), "t")
	if v := plain(view(m)); !strings.Contains(v, "Nothing to take over") {
		t.Fatalf("empty plan:\n%s", v)
	}
	// An empty answer is an error, never an empty block.
	f.plan = ""
	m = pressDrive(t, press(t, m, "esc"), "t")
	if m.tk.err == nil {
		t.Fatalf("empty block accepted:\n%s", plain(view(m)))
	}
}

func TestTakeoverNotOfferedWithoutCopies(t *testing.T) {
	f := &healthFakes{checks: sampleChecks(), plan: sampleBlock}
	d, st := removalState(t)
	ff := &fakes{doneAll: true}
	d = f.deps(ff.deps(d))
	d.Takeover = func(context.Context) (int, bool) { return 0, false }
	m := newTestModel(t, d, st)
	m = pressDrive(t, press(t, moveTo(t, m, "k9s"), "space", "s"), "y")
	if m = press(t, m, "t"); m.mode != modeResult || f.planCalls != 0 {
		t.Fatalf("t without copies: mode %v plan calls %d", m.mode, f.planCalls)
	}
}

func TestTakeoverScreenFromHealth(t *testing.T) {
	f := &healthFakes{checks: sampleChecks(), plan: sampleBlock}
	m := healthModel(t, f)
	for _, row := range []string{"shadowed", "old-versioned"} {
		if row == "old-versioned" {
			f.checks = append(f.checks, doctor.Check{Name: "old-versioned", Status: doctor.WARN, Detail: "not managed by dittybag: /usr/local/bin/kubectl-1-30-0"})
			m = pressDrive(t, m, "r")
		}
		m = pressDrive(t, moveTo(t, m, row), "enter")
		if m.mode != modeTakeover || !strings.Contains(plain(view(m)), "sudo dnf remove kubernetes-client") {
			t.Fatalf("%s: enter:\n%s", row, plain(view(m)))
		}
		if m = press(t, m, "esc"); m.mode != modeBrowse || m.tab != tabHealth {
			t.Fatalf("%s: esc: mode %v tab %d", row, m.mode, m.tab)
		}
	}
	// Enter on another check does nothing.
	if m = press(t, moveTo(t, m, "config"), "enter"); m.mode != modeBrowse {
		t.Fatalf("enter on config: mode %v", m.mode)
	}
}

func TestTakeoverScreenScrolls(t *testing.T) {
	var b strings.Builder
	for i := range 60 {
		fmt.Fprintf(&b, "rm /usr/local/bin/tool%02d\n", i)
	}
	f := &healthFakes{checks: sampleChecks(), plan: b.String()}
	m := pressDrive(t, moveTo(t, healthModel(t, f), "shadowed"), "enter")
	if v := plain(view(m)); strings.Contains(v, "tool59") || !strings.Contains(v, "more lines") {
		t.Fatalf("not paged:\n%s", v)
	}
	m = press(t, m, "G")
	if v := plain(view(m)); !strings.Contains(v, "tool59") {
		t.Fatalf("G:\n%s", v)
	}
	m = press(t, m, "g")
	m = update(t, m, tea.MouseWheelMsg{Button: tea.MouseWheelDown})
	if m.tk.offset != wheelStep {
		t.Fatalf("wheel: offset %d", m.tk.offset)
	}
	m = press(t, m, "k")
	if m.tk.offset != wheelStep-1 {
		t.Fatalf("k: offset %d", m.tk.offset)
	}
}

func TestDoctorRerunsAfterApply(t *testing.T) {
	f := &healthFakes{checks: sampleChecks(), plan: sampleBlock}
	m := resultWithCopies(t, f)
	if m.mode != modeResult || f.doctorCalls != 2 {
		t.Fatalf("mode %v doctor calls %d, want a run after the apply", m.mode, f.doctorCalls)
	}
}

// Health, the cron confirm and the takeover screen fit every size.
func TestHealthScreensFitWindow(t *testing.T) {
	long := strings.Repeat("/a/very/long/path ", 8)
	checks := append(sampleChecks(), doctor.Check{Name: "old-versioned", Status: doctor.WARN, Detail: "not managed: " + long, Fix: "sudo rm " + long})
	setups := []struct {
		name  string
		setup func(t *testing.T, m Model) Model
	}{
		{"health", func(t *testing.T, m Model) Model { return m }},
		{"health end", func(t *testing.T, m Model) Model { return press(t, m, "G") }},
		{"health details", func(t *testing.T, m Model) Model { return press(t, moveTo(t, m, "old-versioned"), "i") }},
		{"cron confirm", func(t *testing.T, m Model) Model { return press(t, moveTo(t, m, "cron"), "enter") }},
		{"takeover", func(t *testing.T, m Model) Model { return pressDrive(t, moveTo(t, m, "shadowed"), "enter") }},
		{"help", func(t *testing.T, m Model) Model { return press(t, m, "?") }},
	}
	for _, size := range [][2]int{{60, 15}, {80, 24}, {120, 30}} {
		for _, s := range setups {
			f := &healthFakes{checks: checks, bin: "/opt/" + strings.Repeat("deep/", 15) + "dittybag", plan: sampleBlock + "sudo rm " + long + "\n"}
			m := resize(t, healthModel(t, f), size[0], size[1])
			m = s.setup(t, m)
			lines := m.screenLines()
			if len(lines) != size[1] {
				t.Fatalf("%v %s: %d lines:\n%s", size, s.name, len(lines), plain(strings.Join(lines, "\n")))
			}
			for _, l := range lines {
				if w := lipgloss.Width(l); w > size[0] {
					t.Fatalf("%v %s: width %d: %q", size, s.name, w, plain(l))
				}
			}
			if !strings.Contains(lines[1]+lines[2], "Health") {
				t.Fatalf("%v %s: no Health tab:\n%s", size, s.name, plain(strings.Join(lines, "\n")))
			}
			if size[0] >= 80 && s.name == "help" && m.helpScrolls() {
				t.Fatalf("%v: help scrolls", size)
			}
		}
	}
}

// The unframed tab bar falls back to short names, then drops the counts,
// so every tab stays on the line.
func TestNarrowTabBarShowsEveryTab(t *testing.T) {
	d, st := kubectlInstalled(t)
	for i := range 1500 {
		d.Config.Krew.Plugins = append(d.Config.Krew.Plugins, fmt.Sprintf("p%04d", i))
	}
	m := resize(t, newTestModel(t, d, st), 60, 15)
	m = press(t, m, fmt.Sprint(tabHealth+1))
	line := plain(m.screenLines()[1])
	for _, n := range tabShort {
		if !strings.Contains(line, n) {
			t.Fatalf("tab %s missing from %q", n, line)
		}
	}
	if lipgloss.Width(line) > 60 {
		t.Fatalf("tab line too wide: %q", line)
	}
	// The rule under it accents the active tab.
	if rule := m.screenLines()[2]; !strings.Contains(plain(rule), "━") {
		t.Fatalf("rule %q", plain(rule))
	}
}

func TestHealthTabByMouse(t *testing.T) {
	f := &healthFakes{checks: sampleChecks()}
	d, st := kubectlInstalled(t)
	m := newTestModel(t, f.deps(d), st)
	m = drive(t, m, m.Init())
	for _, size := range [][2]int{{80, 24}, {120, 30}, {60, 15}} {
		m = press(t, resize(t, m, size[0], size[1]), "1")
		l := m.layout()
		if len(l.tabs) != numTabs {
			t.Fatalf("%v: %d tabs drawn", size, len(l.tabs))
		}
		hit := l.tabs[tabHealth]
		if !strings.Contains(plain(l.tabLabels[tabHealth]), "Health") {
			t.Fatalf("%v: last label %q", size, plain(l.tabLabels[tabHealth]))
		}
		if m = update(t, m, click(hit.x+1, hit.y)); m.tab != tabHealth {
			t.Fatalf("%v: click on Health: tab %d", size, m.tab)
		}
	}
}

func TestSavedIsTheConfigOnDisk(t *testing.T) {
	d, st := removalState(t)
	ff := &fakes{doneAll: true}
	m := newTestModel(t, ff.deps(d), st)
	m = pressDrive(t, press(t, moveTo(t, m, "k9s"), "space", "s"), "y")
	if _, ok := m.Saved().CLIs["k9s"]; ok || !reflect.DeepEqual(cloneConfig(m.Saved()), cloneConfig(ff.saved)) {
		t.Fatalf("Saved() = %+v, saved %+v", m.Saved(), ff.saved)
	}
	_ = apply.Result{}
}

// A comment wrapped on screen stays a comment on every line.
func TestTakeoverWrappedCommentStaysComment(t *testing.T) {
	f := &healthFakes{checks: sampleChecks(), plan: "# " + strings.Repeat("word ", 30) + "\nrm /x\n"}
	m := pressDrive(t, moveTo(t, healthModel(t, f), "shadowed"), "enter")
	n := 0
	for _, l := range strings.Split(plain(view(m)), "\n") {
		if strings.Contains(l, "word") {
			n++
			if !strings.HasPrefix(strings.Trim(l, "│ "), "#") {
				t.Fatalf("wrapped comment line without #: %q", l)
			}
		}
	}
	if n < 2 {
		t.Fatalf("comment not wrapped:\n%s", plain(view(m)))
	}
}
