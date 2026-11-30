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

	"github.com/Andr0id88/kgear/internal/apply"
	"github.com/Andr0id88/kgear/internal/config"
	"github.com/Andr0id88/kgear/internal/doctor"
	"github.com/Andr0id88/kgear/internal/plan"
	"github.com/Andr0id88/kgear/internal/takeover"
)

// healthFakes stands in for doctor, the crontab and takeover.
type healthFakes struct {
	mu          sync.Mutex
	checks      []doctor.Check
	err         error
	doctorCalls int
	scopes      []doctor.Scope
	doctorCtxs  []context.Context
	planCtxs    []context.Context
	planLive    []bool // whether each probe's context was live when it ran

	cron       []string // the kgear lines in the crontab
	cronErr    error
	cronReads  int
	bin        string
	binErr     error
	installed  []string
	removed    int
	installErr error

	complete  bool
	commands  string
	plan      string
	planErr   error
	planCalls int
}

const cronTestLine = "10 11 * * 1-5 /opt/kgear sync # kgear"

func sampleChecks() []doctor.Check {
	return []doctor.Check{
		{Name: "config", Status: doctor.OK, Detail: "config loaded"},
		{Name: "path-bin", Status: doctor.FAIL, Detail: "/home/you/.local/bin is not on PATH", Fix: `add to ~/.bashrc: export PATH="$HOME/.local/bin:$PATH"`},
		{Name: "shadowed", Status: doctor.WARN, Detail: "shadowed by /usr/local/bin/kubectl", Fix: "run kgear takeover"},
		{Name: "cron", Status: doctor.WARN, Detail: "no kgear line in crontab", Fix: "run kgear cron install"},
		{Name: "last-sync", Status: doctor.OK, Detail: "last sync 2026-11-30 11:10"},
		{Name: "kube-skew", Status: doctor.UNREACHABLE, Detail: "context deadline exceeded"},
		{Name: "unmanaged", Status: doctor.OK, Detail: "no unmanaged files in the way"},
	}
}

func (f *healthFakes) deps(d Deps) Deps {
	d.Doctor = func(ctx context.Context, scope doctor.Scope) ([]doctor.Check, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.doctorCalls++
		f.scopes = append(f.scopes, scope)
		f.doctorCtxs = append(f.doctorCtxs, ctx)
		var out []doctor.Check
		for _, c := range f.checks {
			if (scope == doctor.Cluster) == doctor.IsCluster(c.Name) {
				out = append(out, c)
			}
		}
		return out, f.err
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
		f.cron = []string{"10 11 * * 1-5 " + bin + " sync # kgear"}
		return nil
	}
	d.CronRemove = func(context.Context) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.removed++
		f.cron = nil
		return nil
	}
	d.TakeoverPlan = func(ctx context.Context) (takeover.Block, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.planCalls++
		f.planCtxs = append(f.planCtxs, ctx)
		f.planLive = append(f.planLive, ctx.Err() == nil)
		return takeover.Block{Text: f.plan, Commands: f.commands, Complete: f.complete}, f.planErr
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
	return pressDrive(t, m, fmt.Sprint(tabHealth+1)) // the first visit asks the cluster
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
	m0 := newTestModel(t, f.deps(d), st)
	m, open := pressCmd(t, m0, fmt.Sprint(tabHealth+1))
	v := plain(view(m))
	if !strings.Contains(strings.Split(v, "\n")[1], "Health …") || !strings.Contains(v, "running health checks") {
		t.Fatalf("loading:\n%s", v)
	}
	// An error is shown in the body; the cron row stays, and the label
	// says something failed: never bare "Health", which reads all OK.
	f.err = errors.New("doctor exploded")
	m = drive(t, m, tea.Batch(m0.Init(), open))
	v = plain(view(m))
	if !strings.Contains(v, "doctor exploded") || m.visibleRows()[0].name != "cron" {
		t.Fatalf("error:\n%s", v)
	}
	for _, r := range m.visibleRows()[1:] {
		if r.name != "kube-skew" || r.cells[0].text != "-" {
			t.Fatalf("row %s after an error", r.name)
		}
	}
	label := plain(m.layout().tabLabels[tabHealth])
	if strings.TrimSpace(label) != "Health !" {
		t.Fatalf("label after an error %q", label)
	}
	// No checks and no error is an error too, never an empty list.
	f.err = nil
	f.checks = nil
	m = pressDrive(t, m, "r")
	if v := plain(view(m)); !strings.Contains(v, "no checks") {
		t.Fatalf("empty result:\n%s", v)
	}
	if label := strings.TrimSpace(plain(m.layout().tabLabels[tabHealth])); label != "Health !" {
		t.Fatalf("label after an empty result %q", label)
	}
}

func TestHealthStaleRunIgnored(t *testing.T) {
	f := &healthFakes{checks: sampleChecks()}
	m := healthModel(t, f)
	old := m.health.local.seq
	m, _ = pressCmd(t, m, "r")
	if m.health.local.seq == old || !m.health.local.loading {
		t.Fatalf("r did not start a run: seq %d loading %v", m.health.local.seq, m.health.local.loading)
	}
	m = update(t, m, doctorMsg{seq: old, checks: []doctor.Check{{Name: "stale", Status: doctor.FAIL}}})
	for _, n := range healthNames(m) {
		if n == "stale" {
			t.Fatal("a stale run overwrote a newer one")
		}
	}
	if !m.health.local.loading {
		t.Fatal("stale result ended the newer run")
	}
	m = update(t, m, doctorMsg{seq: m.health.local.seq, checks: []doctor.Check{{Name: "fresh", Status: doctor.OK}}})
	// The cluster result of the earlier run stays.
	if got := healthNames(m); strings.Join(got, ",") != "cron,kube-skew,fresh" || m.health.local.loading {
		t.Fatalf("rows %v loading %v", got, m.health.local.loading)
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
		for _, g := range []string{"✓   ", "!   ", "✗   ", "?   ", "○   "} {
			if j := strings.Index(l, g+name+" "); j >= 0 {
				return len([]rune(l[:j])) + 4, i
			}
		}
	}
	t.Fatalf("row %s not on screen:\n%s", name, plain(view(m)))
	return 0, 0
}

// The cluster is asked only on the Health tab: on the first visit and by
// r there. Start, r elsewhere, an apply and a cron change run the local
// checks only.
func TestHealthRecheck(t *testing.T) {
	f := &healthFakes{checks: sampleChecks()}
	d, st := kubectlInstalled(t)
	d = f.deps(d)
	observes := 0
	d.Observe = func(context.Context, *config.Config) plan.State { observes++; return st }
	m := newTestModel(t, d, st)
	m = drive(t, m, m.Init())
	scopes := func() string {
		f.mu.Lock()
		defer f.mu.Unlock()
		return fmt.Sprint(f.scopes)
	}
	L, C := doctor.Local, doctor.Cluster
	if got, want := scopes(), fmt.Sprint([]doctor.Scope{L}); got != want || observes != 1 {
		t.Fatalf("start: scopes %s want %s, observe %d", got, want, observes)
	}
	m = pressDrive(t, m, fmt.Sprint(tabHealth+1))
	if got, want := scopes(), fmt.Sprint([]doctor.Scope{L, C}); got != want {
		t.Fatalf("first visit: %s want %s", got, want)
	}
	// Leaving and coming back does not ask again.
	m = pressDrive(t, pressDrive(t, m, fmt.Sprint(tabCLIs+1)), fmt.Sprint(tabHealth+1))
	if got, want := scopes(), fmt.Sprint([]doctor.Scope{L, C}); got != want {
		t.Fatalf("second visit: %s want %s", got, want)
	}
	m = pressDrive(t, m, "r")
	if got := scopes(); !strings.HasSuffix(got, "1 2 2 1]") && !strings.HasSuffix(got, "1 2 1 2]") {
		t.Fatalf("r on Health: %s", got)
	}
	if observes != 1 {
		t.Fatalf("r on Health checked versions")
	}
	// r elsewhere (CLIs, Home): versions and the local checks, never the
	// cluster.
	for i, tab := range []int{tabCLIs, tabHome} {
		n := len(f.scopes)
		m = pressDrive(t, press(t, m, fmt.Sprint(tab+1)), "r")
		if m.tab != tab || len(f.scopes) != n+1 || f.scopes[n] != L || observes != 2+i {
			t.Fatalf("r on tab %d: scopes %v observe %d", tab, f.scopes, observes)
		}
	}
	// The local run kept the cluster result.
	m = press(t, m, fmt.Sprint(tabHealth+1))
	if r, ok := m.check(row{key: itemKey{kindCheck, "kube-skew"}, name: "kube-skew"}); !ok || r.Status != doctor.UNREACHABLE {
		t.Fatalf("kube-skew lost after a local run: %+v %v", r, ok)
	}
}

// Until the cluster checks ran, the ones that apply are dim rows that do
// not count in the badge.
func TestClusterChecksPendingRows(t *testing.T) {
	f := &healthFakes{checks: []doctor.Check{{Name: "config", Status: doctor.OK, Detail: "config loaded"}}}
	d, st := kubectlInstalled(t)
	d.Config.CLIs["talosctl"] = d.Config.CLIs["k9s"]
	m := newTestModel(t, f.deps(d), st)
	m = drive(t, m, m.Init())
	m, open := pressCmd(t, m, fmt.Sprint(tabHealth+1))
	v := plain(view(m))
	if !strings.Contains(v, "kube-skew") || !strings.Contains(v, "talos-skew") || !strings.Contains(v, "NOT CHECKED") {
		t.Fatalf("no pending rows:\n%s", v)
	}
	// Pending rows are not counted: every local check passed.
	idle := m
	idle.health.cluster.loading = false
	if b := idle.healthBadge(); b != "" {
		t.Fatalf("badge counts pending rows: %q", b)
	}
	// A failed cluster run leaves them waiting for r, and says it failed.
	f.err = errors.New("cancelled")
	m = drive(t, m, open)
	if v := plain(view(m)); !strings.Contains(v, "not checked yet (press r here)") || !strings.Contains(v, "cluster checks failed") {
		t.Fatalf("pending text:\n%s", v)
	}
	if b := m.healthBadge(); b != "!" {
		t.Fatalf("badge with a failed cluster run %q", b)
	}
	// Without kubectl or talosctl nothing is pending.
	d2, st2 := kubectlInstalled(t)
	delete(d2.Config.CLIs, "kubectl")
	st2.CLIs["kubectl"] = plan.CLIState{}
	m2 := newTestModel(t, (&healthFakes{}).deps(d2), st2)
	if p := m2.clusterPending(); len(p) != 0 {
		t.Fatalf("pending %v without kubectl", p)
	}
}

// A new run cancels the one it supersedes, so r never stacks probes.
func TestSupersededRunsCancelled(t *testing.T) {
	f := &healthFakes{checks: sampleChecks(), commands: sampleCommands, plan: sampleBlock}
	m := healthModel(t, f)
	m, first := pressCmd(t, m, "r")
	m, second := pressCmd(t, m, "r")
	m = drive(t, m, tea.Batch(first, second))
	f.mu.Lock()
	ctxs := f.doctorCtxs[len(f.doctorCtxs)-4:]
	f.mu.Unlock()
	// first: cluster and local of the first r; both superseded.
	cancelled := 0
	for _, c := range ctxs {
		if c.Err() != nil {
			cancelled++
		}
	}
	if cancelled != 4 { // the second pair is released once applied
		t.Fatalf("%d of 4 contexts done", cancelled)
	}
	if m.health.local.cancel != nil || m.health.cluster.cancel != nil {
		t.Fatal("a finished run kept its cancel func")
	}
	// The takeover probes stop on esc and when the screen opens again.
	m = moveTo(t, m, "shadowed")
	m, p1 := pressCmd(t, m, "enter")
	m = drive(t, press(t, m, "esc"), p1)
	f.mu.Lock()
	live := f.planLive[0]
	f.mu.Unlock()
	if live {
		t.Fatal("esc left the owner probes running")
	}
	m, p2 := pressCmd(t, m, "enter")
	m, p3 := pressCmd(t, press(t, m, "esc"), "enter")
	_ = drive(t, m, tea.Batch(p2, p3))
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.planCtxs) != 3 || f.planCtxs[0].Err() == nil || f.planCtxs[1].Err() == nil {
		t.Fatalf("takeover probes not cancelled: %d calls", len(f.planCtxs))
	}
}

// A result that reorders the checks keeps the cursor on the same check.
func TestHealthCursorFollowsCheck(t *testing.T) {
	f := &healthFakes{checks: sampleChecks()}
	m := moveTo(t, healthModel(t, f), "unmanaged")
	m, _ = pressCmd(t, m, "r")
	checks := sampleChecks()
	for i := range checks {
		if checks[i].Name == "unmanaged" {
			checks[i].Status = doctor.FAIL
		}
	}
	m = update(t, m, doctorMsg{seq: m.health.local.seq, checks: checks})
	if r, _ := m.currentRow(); r.name != "unmanaged" {
		t.Fatalf("cursor on %s", r.name)
	}
	if healthNames(m)[1] != "path-bin" || m.cursor[tabHealth] == 6 {
		t.Fatalf("order did not change: %v", healthNames(m))
	}
}

func TestTakeoverEnterOnOKRow(t *testing.T) {
	checks := sampleChecks()
	for i := range checks {
		if checks[i].Name == "shadowed" {
			checks[i] = doctor.Check{Name: "shadowed", Status: doctor.OK, Detail: "no managed binary is shadowed"}
		}
	}
	f := &healthFakes{checks: checks, commands: sampleCommands, plan: sampleBlock}
	m := press(t, moveTo(t, healthModel(t, f), "shadowed"), "enter")
	if m.mode != modeBrowse || m.status != "nothing to take over" || f.planCalls != 0 {
		t.Fatalf("mode %v status %q calls %d", m.mode, m.status, f.planCalls)
	}
	if strings.Contains(keyBar(m), "show commands") {
		t.Fatalf("bar offers takeover: %q", keyBar(m))
	}
}

// Live lines wrap only at spaces outside quotes, with " \" continuations,
// so text selected off the screen is the same command.
func TestShellWrap(t *testing.T) {
	line := "sudo rm /usr/local/bin/kubectl '/opt/My Tools/helm' /usr/local/bin/k9s /usr/local/bin/flux \"my \\\"x\\\" y\""
	for _, w := range []int{20, 30, 45} {
		parts := shellWrap(line, w)
		if len(parts) < 2 {
			t.Fatalf("w %d: not wrapped", w)
		}
		for i, p := range parts[:len(parts)-1] {
			if !strings.HasSuffix(p, " \\") {
				t.Fatalf("w %d: line %d without continuation: %q", w, i, p)
			}
		}
		joined := strings.Join(parts, "\n")
		joined = strings.ReplaceAll(joined, " \\\n    ", " ")
		if joined != line {
			t.Fatalf("w %d: rejoined\n%q\nwant\n%q", w, joined, line)
		}
		for _, p := range parts {
			if strings.Count(p, "'")%2 != 0 {
				t.Fatalf("w %d: broke inside quotes: %q", w, p)
			}
		}
	}
	if got := shellWrap("short", 20); len(got) != 1 || got[0] != "short" {
		t.Fatalf("short: %q", got)
	}
	// On screen, c still copies the unwrapped block.
	f := &healthFakes{checks: sampleChecks(), commands: line + "\n", plan: "# head\n" + line + "\n"}
	m := pressDrive(t, moveTo(t, resize(t, healthModel(t, f), 60, 15), "shadowed"), "enter")
	if v := plain(view(m)); !strings.Contains(v, " \\") {
		t.Fatalf("no continuation on screen:\n%s", v)
	}
	if _, cmd := pressCmd(t, m, "c"); clipboardText(t, cmd) != line+"\n" {
		t.Fatal("c did not copy the unwrapped command")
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
	f := &healthFakes{checks: sampleChecks(), bin: "/opt/kgear"}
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
	if len(f.installed) != 1 || f.installed[0] != "/opt/kgear" {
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
	msg := "/home/you/.cache/go-build/x/kgear is a temporary build; a cron entry for it would break. Install kgear first (install.sh) and run cron install from there"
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
	f := &healthFakes{checks: sampleChecks(), bin: "/opt/kgear", installErr: errors.New("write crontab: permission denied")}
	m := healthModel(t, f)
	m = pressDrive(t, press(t, moveTo(t, m, "cron"), "enter"), "y")
	if v := plain(view(m)); !strings.Contains(v, "permission denied") {
		t.Fatalf("error not shown:\n%s", v)
	}
}

const sampleCommands = "sudo rm /usr/local/bin/kubectl /usr/local/bin/helm\nsudo dnf remove kubernetes-client\n"

const sampleBlock = `# kgear manages these now; remove the old copies so they stop shadowing it.

# 1. Manual installs
sudo rm /usr/local/bin/kubectl /usr/local/bin/helm

# 2. Package-managed copies
sudo dnf remove kubernetes-client

# Afterwards, ` + "`kgear doctor`" + ` should show no shadowed binaries.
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
	f := &healthFakes{checks: sampleChecks(), commands: sampleCommands, plan: sampleBlock}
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
	if got := clipboardText(t, cmd); got != "sudo rm /usr/local/bin/kubectl /usr/local/bin/helm\nsudo dnf remove kubernetes-client\n" {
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
	f.commands = ""
	f.complete = true
	f.plan = "Nothing to take over: every managed tool already resolves to /home/you/.local/bin.\n"
	m = pressDrive(t, press(t, m, "esc"), "t")
	if v := plain(view(m)); !strings.Contains(v, "Nothing to take over") {
		t.Fatalf("empty plan:\n%s", v)
	}
	// An empty answer is an error, never an empty block.
	f.plan = ""
	m = pressDrive(t, m, "r")
	if m.tk.err == nil {
		t.Fatalf("empty block accepted:\n%s", plain(view(m)))
	}
}

func TestTakeoverNotOfferedWithoutCopies(t *testing.T) {
	f := &healthFakes{checks: sampleChecks(), commands: sampleCommands, plan: sampleBlock}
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
	f := &healthFakes{checks: sampleChecks(), commands: sampleCommands, plan: sampleBlock}
	m := healthModel(t, f)
	for _, row := range []string{"shadowed", "old-versioned"} {
		if row == "old-versioned" {
			f.checks = append(f.checks, doctor.Check{Name: "old-versioned", Status: doctor.WARN, Detail: "not managed by kgear: /usr/local/bin/kubectl-1-30-0"})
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
	f := &healthFakes{checks: sampleChecks(), commands: sampleCommands, plan: sampleBlock}
	m := resultWithCopies(t, f)
	if m.mode != modeResult || f.doctorCalls != 2 || fmt.Sprint(f.scopes) != fmt.Sprint([]doctor.Scope{doctor.Local, doctor.Local}) {
		t.Fatalf("mode %v doctor scopes %v, want a local run after the apply", m.mode, f.scopes)
	}
}

// Health, the cron confirm and the takeover screen fit every size.
// healthSetups put a Health tab model into each of its screens.
var healthSetups = []struct {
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

// healthScreenModel is a Health tab model with long checks that stress
// wrapping.
func healthScreenModel(t *testing.T) Model {
	t.Helper()
	long := strings.Repeat("/a/very/long/path ", 8)
	checks := append(sampleChecks(), doctor.Check{Name: "old-versioned", Status: doctor.WARN, Detail: "not managed: " + long, Fix: "sudo rm " + long})
	f := &healthFakes{checks: checks, bin: "/opt/" + strings.Repeat("deep/", 15) + "kgear", commands: sampleCommands, plan: sampleBlock + "sudo rm " + long + "\n"}
	return healthModel(t, f)
}

func TestHealthScreensFitWindow(t *testing.T) {
	for _, size := range [][2]int{{60, 15}, {80, 24}, {120, 30}, {200, 50}, {330, 80}} {
		for _, s := range healthSetups {
			m := resize(t, healthScreenModel(t), size[0], size[1])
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
		m = press(t, resize(t, m, size[0], size[1]), fmt.Sprint(tabCLIs+1))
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

// A cron change re-runs only the local checks: the cluster is asked again
// only by r on the Health tab.
func TestCronChangeRerunsOnlyLocalChecks(t *testing.T) {
	for _, c := range []struct {
		name string
		cron []string
	}{{"install", nil}, {"remove", []string{cronTestLine}}} {
		t.Run(c.name, func(t *testing.T) {
			f := &healthFakes{checks: sampleChecks(), bin: "/opt/kgear", cron: c.cron}
			m := healthModel(t, f)
			f.mu.Lock()
			before := len(f.scopes)
			f.mu.Unlock()
			pressDrive(t, press(t, moveTo(t, m, "cron"), "enter"), "y")
			f.mu.Lock()
			defer f.mu.Unlock()
			after := f.scopes[before:]
			if len(after) != 1 || after[0] != doctor.Local {
				t.Fatalf("doctor runs after the cron change: %v", after)
			}
		})
	}
}

// Before any config is saved, a weekday sync would only exit 2 (no
// config): the cron row refuses to install the line until a save, but
// still removes an existing one.
func TestCronInstallNeedsASavedConfig(t *testing.T) {
	firstRun := func(f *healthFakes) Model {
		d, st := kubectlInstalled(t)
		d.FirstRun = true
		d.SaveConfig = func(*config.Config) error { return nil }
		m := newTestModel(t, f.deps(d), st)
		m = drive(t, m, m.Init())
		m = press(t, m, "x") // past the welcome
		return pressDrive(t, m, fmt.Sprint(tabHealth+1))
	}
	f := &healthFakes{checks: sampleChecks(), bin: "/opt/kgear"}
	m := press(t, moveTo(t, firstRun(f), "cron"), "enter")
	if m.mode != modeBrowse || m.status != "apply or save first: sync needs a config" {
		t.Fatalf("mode %v status %q", m.mode, m.status)
	}
	if m = pressDrive(t, m, "y"); len(f.installed) != 0 {
		t.Fatalf("installed %v", f.installed)
	}
	// Once saved, the confirm is asked.
	m = pressDrive(t, m, "w")
	if m.d.FirstRun {
		t.Fatalf("w did not save: status %q", m.status)
	}
	if m = press(t, moveTo(t, m, "cron"), "enter"); m.mode != modeCron {
		t.Fatalf("after a save: mode %v status %q", m.mode, m.status)
	}
	// Removing an existing line needs no config.
	f = &healthFakes{checks: sampleChecks(), cron: []string{cronTestLine}}
	if m = press(t, moveTo(t, firstRun(f), "cron"), "enter"); m.mode != modeCron {
		t.Fatalf("remove on a first run: mode %v status %q", m.mode, m.status)
	}
}

func TestTakeoverDoesNotCopyNoOpMessage(t *testing.T) {
	f := &healthFakes{checks: sampleChecks(), plan: "Nothing to take over: every managed tool already resolves to /home/you/.local/bin.\n"}
	m := pressDrive(t, moveTo(t, healthModel(t, f), "shadowed"), "enter")
	_, cmd := pressCmd(t, m, "c")
	if cmd != nil {
		t.Fatal("offered to copy prose as a shell command")
	}
}

func TestResultContinuesToHandoverAndCanRecheck(t *testing.T) {
	f := &healthFakes{checks: sampleChecks(), commands: sampleCommands, plan: sampleBlock}
	m := resultWithCopies(t, f)
	m = pressDrive(t, m, "enter")
	if m.mode != modeTakeover {
		t.Fatalf("continue skipped handover: %v", m.mode)
	}
	f.commands = ""
	f.complete = true
	f.plan = "Nothing to take over: every managed tool already resolves to /home/you/.local/bin.\n"
	m = pressDrive(t, m, "r")
	if !strings.Contains(plain(view(m)), "Nothing to take over") {
		t.Fatal("recheck did not update handover")
	}
	if _, cmd := pressCmd(t, m, "c"); cmd != nil {
		t.Fatal("recheck kept stale removal commands")
	}
	m = press(t, m, "esc")
	if m.mode != modeResult {
		t.Fatalf("return: %v", m.mode)
	}
	if m.offersTakeover() {
		t.Fatal("completed handover still offered")
	}
}

func TestHandoverRecheckRefreshesHealthAfterCompletion(t *testing.T) {
	f := &healthFakes{checks: sampleChecks(), commands: sampleCommands, plan: sampleBlock}
	m := pressDrive(t, moveTo(t, healthModel(t, f), "shadowed"), "enter")
	f.commands, f.complete = "", true
	f.plan = "Nothing to take over: every managed tool already resolves to /home/you/.local/bin.\n"
	for i, c := range f.checks {
		if c.Name == "shadowed" {
			f.checks[i].Status = doctor.OK
			f.checks[i].Detail = "no managed binary is shadowed"
		}
	}
	m = pressDrive(t, m, "r")
	c, ok := m.check(row{key: itemKey{kindCheck, "shadowed"}, name: "shadowed"})
	if !ok || c.Status != doctor.OK {
		t.Fatalf("Health kept stale handover warning: %+v", c)
	}
}
