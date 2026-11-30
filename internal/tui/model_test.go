package tui

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/Andr0id88/dittybag/internal/catalog"
	"github.com/Andr0id88/dittybag/internal/config"
	"github.com/Andr0id88/dittybag/internal/krew"
	"github.com/Andr0id88/dittybag/internal/plan"
	"github.com/Andr0id88/dittybag/internal/version"
)

func mustV(t *testing.T, s string) version.V {
	t.Helper()
	v, err := version.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func testCatalog(t *testing.T) *catalog.Catalog {
	t.Helper()
	cat, err := catalog.Load()
	if err != nil {
		t.Fatal(err)
	}
	return cat
}

// newTestModel builds a model from fixed config and state, as if Observe had
// returned st, at 80x24.
func newTestModel(t *testing.T, d Deps, st plan.State) Model {
	t.Helper()
	if d.Catalog == nil {
		d.Catalog = testCatalog(t)
	}
	m := New(d)
	// The real timers are checked in TestHealthDebounce and
	// TestProgressCoalesced; here they only slow the flows down.
	m.healthDelay, m.frameEvery = time.Millisecond, time.Millisecond
	m = update(t, m, tea.WindowSizeMsg{Width: 80, Height: 24})
	return update(t, m, stateMsg{st: st})
}

func update(t *testing.T, m Model, msg tea.Msg) Model {
	t.Helper()
	nm, _ := m.Update(msg)
	got, ok := nm.(Model)
	if !ok {
		t.Fatalf("Update returned %T", nm)
	}
	return got
}

// key builds the key press Bubble Tea delivers for a keystroke name.
func key(s string) tea.KeyPressMsg {
	switch s {
	case "space":
		return tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
	case "tab":
		return tea.KeyPressMsg{Code: tea.KeyTab}
	case "shift+tab":
		return tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEscape}
	case "down":
		return tea.KeyPressMsg{Code: tea.KeyDown}
	case "up":
		return tea.KeyPressMsg{Code: tea.KeyUp}
	case "end":
		return tea.KeyPressMsg{Code: tea.KeyEnd}
	case "ctrl+c":
		return tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}
	case "ctrl+p":
		return tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl}
	case "ctrl+z":
		return tea.KeyPressMsg{Code: 'z', Mod: tea.ModCtrl}
	case "ctrl+y":
		return tea.KeyPressMsg{Code: 'y', Mod: tea.ModCtrl}
	}
	r := []rune(s)
	if len(r) != 1 {
		panic("unknown key " + s)
	}
	return tea.KeyPressMsg{Code: r[0], Text: s}
}

func press(t *testing.T, m Model, keys ...string) Model {
	t.Helper()
	for _, k := range keys {
		m = update(t, m, key(k))
	}
	return m
}

// typeText types s one key at a time.
func typeText(t *testing.T, m Model, s string) Model {
	t.Helper()
	for _, r := range s {
		m = update(t, m, tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	return m
}

// moveTo puts the cursor on the named row of the current tab.
func moveTo(t *testing.T, m Model, name string) Model {
	t.Helper()
	m = press(t, m, "g")
	for range 500 {
		if r, ok := m.currentRow(); ok && r.name == name {
			return m
		}
		m = press(t, m, "down")
	}
	t.Fatalf("row %q not found in tab %d", name, m.tab)
	return m
}

func view(m Model) string { return m.View().Content }

var ansiRe = regexp.MustCompile(`\x1b\[[0-9;]*m`)

// plain strips colour codes.
func plain(s string) string { return ansiRe.ReplaceAllString(s, "") }

func pinned(t *testing.T, s string) config.Policy {
	return config.Policy{Kind: config.Pin, Pin: mustV(t, s)}
}

// kubectlInstalled: kubectl pinned and installed, k9s configured but absent.
func kubectlInstalled(t *testing.T) (Deps, plan.State) {
	v := mustV(t, "1.34.2")
	cfg := &config.Config{Version: 1, CLIs: map[string]config.Policy{
		"kubectl": pinned(t, "1.34.2"),
		"k9s":     {Kind: config.TrackLatest},
	}}
	st := plan.State{
		CLIs: map[string]plan.CLIState{
			"kubectl": {Installed: []version.V{v}, Active: &v},
			"k9s":     {Available: []version.V{mustV(t, "0.50.6")}},
		},
		HaveKubectl: true,
	}
	return Deps{Config: cfg}, st
}

func TestToggleInstalledAddsRemoval(t *testing.T) {
	d, st := kubectlInstalled(t)
	m := newTestModel(t, d, st)
	m = press(t, moveTo(t, m, "kubectl"), "space")
	if _, ok := m.Draft().CLIs["kubectl"]; ok {
		t.Fatal("kubectl still in draft after untick")
	}
	if got := m.Removals().CLIs; !reflect.DeepEqual(got, []string{"kubectl"}) {
		t.Fatalf("Removals().CLIs = %v, want [kubectl]", got)
	}
	// k9s is configured but not installed: unticking only drops it.
	m = press(t, moveTo(t, m, "k9s"), "space")
	if _, ok := m.Draft().CLIs["k9s"]; ok {
		t.Fatal("k9s still in draft after untick")
	}
	if got := m.Removals().CLIs; !reflect.DeepEqual(got, []string{"kubectl"}) {
		t.Fatalf("Removals().CLIs = %v, want only kubectl", got)
	}
	if !strings.Contains(view(m), "removed on apply") {
		t.Fatalf("unticked installed row not marked:\n%s", view(m))
	}
	// The saved config is untouched.
	if _, ok := d.Config.CLIs["kubectl"]; !ok {
		t.Fatal("toggling modified the saved config")
	}
}

func TestRetoggleClearsRemoval(t *testing.T) {
	d, st := kubectlInstalled(t)
	m := newTestModel(t, d, st)
	m = press(t, moveTo(t, m, "kubectl"), "space", "space")
	if got := m.Removals(); !reflect.DeepEqual(got, plan.Removals{}) {
		t.Fatalf("Removals() = %+v, want empty", got)
	}
	if got := m.Draft().CLIs["kubectl"]; got != pinned(t, "1.34.2") {
		t.Fatalf("re-ticked kubectl policy = %+v, want its previous pin", got)
	}
	if m.dirty() {
		t.Fatal("draft differs from saved after untick+retick")
	}
}

func TestTickNewCLI(t *testing.T) {
	d, st := kubectlInstalled(t)
	m := newTestModel(t, d, st)
	m = press(t, moveTo(t, m, "stern"), "space")
	if got := m.Draft().CLIs["stern"]; got.Kind != config.TrackLatest {
		t.Fatalf("new tool policy = %+v, want track latest", got)
	}
}

func TestPCyclesPolicy(t *testing.T) {
	d, st := kubectlInstalled(t)
	m := moveTo(t, newTestModel(t, d, st), "kubectl")
	want := []config.Policy{
		{Kind: config.TrackMinor, Major: 1, Minor: 34},
		{Kind: config.TrackLatest},
		pinned(t, "1.34.2"),
	}
	for i, w := range want {
		m = press(t, m, "p")
		if got := m.Draft().CLIs["kubectl"]; got != w {
			t.Fatalf("after %d presses: %+v, want %+v", i+1, got, w)
		}
	}
	if !strings.Contains(view(m), "pinned 1.34.2") {
		t.Fatalf("policy label missing:\n%s", view(m))
	}
}

func TestTabSwitchWraps(t *testing.T) {
	d, st := kubectlInstalled(t)
	m := newTestModel(t, d, st)
	for i := range numTabs {
		m = press(t, m, "tab")
		if want := (i + 1) % numTabs; m.tab != want {
			t.Fatalf("tab press %d: tab %d, want %d", i+1, m.tab, want)
		}
	}
	m = press(t, m, "shift+tab")
	if m.tab != tabHealth {
		t.Fatalf("shift+tab from first: tab %d, want %d", m.tab, tabHealth)
	}
}

func TestSectionErrorRendered(t *testing.T) {
	d, st := kubectlInstalled(t)
	d.Config.Helm.Repos = map[string]string{"jetstack": "https://charts.jetstack.io"}
	st.HaveHelm = true
	st.HelmErr = errors.New("helm repo list: exit status 1: boom")
	m := press(t, newTestModel(t, d, st), "tab", "tab")
	v := view(m)
	if !strings.Contains(v, "boom") {
		t.Fatalf("helm error not shown:\n%s", v)
	}
	if strings.Contains(v, "no helm repos") {
		t.Fatalf("error rendered as an empty list:\n%s", v)
	}
	// Also on the helm plugins tab.
	if v := view(press(t, m, "tab")); !strings.Contains(v, "boom") {
		t.Fatalf("helm error not shown on plugins tab:\n%s", v)
	}
}

func TestCLIErrorRendered(t *testing.T) {
	d, st := kubectlInstalled(t)
	cs := st.CLIs["k9s"]
	cs.Err = errors.New("GitHub rate limit")
	st.CLIs["k9s"] = cs
	if v := view(newTestModel(t, d, st)); !strings.Contains(v, "GitHub rate limit") {
		t.Fatalf("CLI error not shown:\n%s", v)
	}
}

func TestQuitWithChangesAsks(t *testing.T) {
	d, st := kubectlInstalled(t)
	m := newTestModel(t, d, st)

	// Clean: q quits at once.
	if _, cmd := m.Update(key("q")); cmd == nil || !isQuit(cmd) {
		t.Fatal("q on a clean draft did not quit")
	}

	m = press(t, moveTo(t, m, "kubectl"), "space")
	nm, cmd := m.Update(key("q"))
	m = nm.(Model)
	if cmd != nil && isQuit(cmd) {
		t.Fatal("q with changes quit without asking")
	}
	if !strings.Contains(view(m), "Discard changes? [y/N]") {
		t.Fatalf("no discard prompt:\n%s", view(m))
	}
	// Anything but y returns to the list with the draft intact.
	m = press(t, m, "n")
	if strings.Contains(view(m), "Discard changes?") || !m.dirty() {
		t.Fatal("n did not return with the draft intact")
	}
	m = press(t, m, "q")
	if _, cmd := m.Update(key("y")); cmd == nil || !isQuit(cmd) {
		t.Fatal("y did not quit")
	}
}

func isQuit(cmd tea.Cmd) bool {
	_, ok := cmd().(tea.QuitMsg)
	return ok
}

func TestAddHelmRepo(t *testing.T) {
	d, st := kubectlInstalled(t)
	m := press(t, newTestModel(t, d, st), "tab", "tab", "a")
	m = typeText(t, m, "jetstack")
	m = press(t, m, "tab")
	m = typeText(t, m, "https://charts.jetstack.io")
	m = press(t, m, "enter")
	if got := m.Draft().Helm.Repos["jetstack"]; got != "https://charts.jetstack.io" {
		t.Fatalf("repo not added: %v", m.Draft().Helm.Repos)
	}
	if m.mode != modeBrowse {
		t.Fatalf("dialog still open: mode %v", m.mode)
	}
	if got := m.Draft().CLIs["helm"]; got.Kind != config.TrackLatest {
		t.Fatalf("helm not auto-ticked: %+v", m.Draft().CLIs)
	}
	if !strings.Contains(view(m), "jetstack") {
		t.Fatalf("new repo not listed:\n%s", view(m))
	}
}

func TestAddHelmRepoValidation(t *testing.T) {
	d, st := kubectlInstalled(t)
	d.Config.Helm.Repos = map[string]string{"jetstack": "https://charts.jetstack.io"}
	cases := []struct{ name, url, want string }{
		{"", "https://x.example", "name"},
		{"jetstack", "https://x.example", "already"},
		{"x", "ftp://x.example", "https://"},
		{"x", "", "https://"},
	}
	for _, c := range cases {
		m := press(t, newTestModel(t, d, st), "tab", "tab", "a")
		m = typeText(t, m, c.name)
		m = press(t, m, "tab")
		m = typeText(t, m, c.url)
		m = press(t, m, "enter")
		if m.mode != modeAdd {
			t.Fatalf("%+v: dialog closed on invalid input", c)
		}
		if !strings.Contains(view(m), c.want) {
			t.Fatalf("%+v: error mentioning %q not shown:\n%s", c, c.want, view(m))
		}
		if len(m.Draft().Helm.Repos) != 1 {
			t.Fatalf("%+v: repo added despite invalid input", c)
		}
		m = press(t, m, "esc")
		if m.mode != modeBrowse {
			t.Fatal("esc did not close the dialog")
		}
	}
}

func TestAddHelmRepoHTTPWarns(t *testing.T) {
	d, st := kubectlInstalled(t)
	m := press(t, newTestModel(t, d, st), "tab", "tab", "a")
	m = typeText(t, m, "local")
	m = press(t, m, "tab")
	m = typeText(t, m, "http://charts.local")
	if !strings.Contains(view(m), "not encrypted") {
		t.Fatalf("no http warning:\n%s", view(m))
	}
	m = press(t, m, "enter")
	if m.Draft().Helm.Repos["local"] != "http://charts.local" {
		t.Fatal("http repo rejected")
	}
}

func TestAddHelmPluginDerivesName(t *testing.T) {
	d, st := kubectlInstalled(t)
	m := press(t, newTestModel(t, d, st), "tab", "tab", "tab", "a")
	m = typeText(t, m, "https://github.com/databus23/helm-diff")
	m = press(t, m, "enter")
	if got := m.Draft().Helm.Plugins["diff"]; got != "https://github.com/databus23/helm-diff" {
		t.Fatalf("plugin not added as diff: %v", m.Draft().Helm.Plugins)
	}
	if _, ok := m.Draft().CLIs["helm"]; !ok {
		t.Fatal("helm not auto-ticked")
	}
}

func TestHelmRepoAutoTicksHelm(t *testing.T) {
	d, st := kubectlInstalled(t)
	st.HaveHelm = true
	st.HelmRepos = map[string]string{"bitnami": "https://charts.bitnami.com/bitnami"}
	m := press(t, newTestModel(t, d, st), "tab", "tab")
	m = press(t, moveTo(t, m, "bitnami"), "space")
	if got := m.Draft().Helm.Repos["bitnami"]; got != "https://charts.bitnami.com/bitnami" {
		t.Fatalf("repo not ticked with its URL: %v", m.Draft().Helm.Repos)
	}
	if got, ok := m.Draft().CLIs["helm"]; !ok || got.Kind != config.TrackLatest {
		t.Fatalf("helm not auto-ticked as track latest: %+v", m.Draft().CLIs)
	}
	if !strings.Contains(view(m), "added helm, needed for helm repos") {
		t.Fatalf("no auto-tick message:\n%s", view(m))
	}
}

func TestKrewPluginAutoTicksKubectl(t *testing.T) {
	cfg := &config.Config{Version: 1, CLIs: map[string]config.Policy{}}
	d := Deps{Config: cfg, KrewIndex: nil}
	m := newTestModel(t, d, plan.State{CLIs: map[string]plan.CLIState{}})
	m = update(t, m, krewIndexMsg{entries: []krew.IndexEntry{{Name: "neat", Description: "Remove clutter"}}})
	m = press(t, m, "tab")
	m = press(t, moveTo(t, m, "neat"), "space")
	if !reflect.DeepEqual(m.Draft().Krew.Plugins, []string{"neat"}) {
		t.Fatalf("krew plugins = %v", m.Draft().Krew.Plugins)
	}
	if got := m.Draft().CLIs["kubectl"]; got.Kind != config.TrackLatest {
		t.Fatalf("kubectl not auto-ticked: %+v", m.Draft().CLIs)
	}
	if !strings.Contains(view(m), "added kubectl, needed for krew plugins") {
		t.Fatalf("no auto-tick message:\n%s", view(m))
	}
}

func TestKrewNotInstalledLine(t *testing.T) {
	d, st := kubectlInstalled(t)
	d.Config.Krew.Plugins = []string{"neat"}
	m := press(t, newTestModel(t, d, st), "tab")
	v := view(m)
	if !strings.Contains(v, "krew not installed; it will be installed when you apply") || !strings.Contains(v, "neat") {
		t.Fatalf("krew tab without krew:\n%s", v)
	}
}

func TestKrewErrorRendered(t *testing.T) {
	d, st := kubectlInstalled(t)
	d.Config.Krew.Plugins = []string{"neat"}
	st.KrewPresent = true
	st.KrewErr = errors.New("receipt unreadable")
	if v := view(press(t, newTestModel(t, d, st), "tab")); !strings.Contains(v, "receipt unreadable") {
		t.Fatalf("krew error not shown:\n%s", v)
	}
}

func TestLoadingShowsSpinner(t *testing.T) {
	d, _ := kubectlInstalled(t)
	d.Catalog = testCatalog(t)
	m := update(t, New(d), tea.WindowSizeMsg{Width: 80, Height: 24})
	if v := view(m); !strings.Contains(v, "checking versions...") {
		t.Fatalf("no loading line:\n%s", v)
	}
}

func TestFirstRunBanner(t *testing.T) {
	d, st := kubectlInstalled(t)
	d.FirstRun = true
	d.Adopted = []string{"cli:kubectl", "krew:neat"}
	d.Config.Krew.Plugins = []string{"neat"}
	m := newTestModel(t, d, st)
	v := flat(view(m))
	if !strings.Contains(v, "First run: found 1 CLI and 1 krew plugin on this machine. Nothing changes until you press s.") {
		t.Fatalf("no first-run banner:\n%s", view(m))
	}
	if strings.Contains(view(m), "adopted") {
		t.Fatalf("rows still carry an adopted label:\n%s", view(m))
	}
}

func TestFilter(t *testing.T) {
	d, st := kubectlInstalled(t)
	m := press(t, newTestModel(t, d, st), "/")
	m = typeText(t, m, "stern")
	m = press(t, m, "enter")
	rows := m.visibleRows()
	if len(rows) != 1 || rows[0].name != "stern" {
		t.Fatalf("filtered rows = %v", rows)
	}
	m = press(t, m, "esc")
	if len(m.visibleRows()) < 5 {
		t.Fatal("esc did not clear the filter")
	}
}

func TestFooter(t *testing.T) {
	d, st := kubectlInstalled(t)
	m := newTestModel(t, d, st)
	v := plain(view(m))
	if head := strings.Split(v, "\n")[0]; !strings.Contains(head, "2 in config · 1 to install · last sync never") {
		t.Fatalf("header summary:\n%s", v)
	}
	if !strings.Contains(keyBar(m), "s apply") {
		t.Fatalf("no apply key:\n%s", v)
	}
}

func TestStatuses(t *testing.T) {
	a, b, c := mustV(t, "3.19.0"), mustV(t, "3.19.2"), mustV(t, "4.0.1")
	cfg := &config.Config{Version: 1, CLIs: map[string]config.Policy{
		"helm":    {Kind: config.TrackLatest},
		"k9s":     {Kind: config.TrackLatest},
		"kubectl": {Kind: config.TrackLatest},
	}}
	st := plan.State{CLIs: map[string]plan.CLIState{
		"helm":    {Installed: []version.V{a}, Active: &a, Available: []version.V{a, b, c}},
		"k9s":     {Installed: []version.V{b}, Active: &b, Available: []version.V{b}},
		"kubectl": {Conflicts: []string{"/home/u/.local/bin/kubectl"}},
	}}
	v := plain(view(newTestModel(t, Deps{Config: cfg}, st)))
	for _, want := range []string{"↑ ● helm", "3.19.2 available", "✓ ● k9s", "up to date", "! ● kubectl", "not managed: /home/u/.local/bin/kube", "1 update"} {
		if !strings.Contains(v, want) {
			t.Fatalf("missing %q:\n%s", want, v)
		}
	}
	st.CLIs["helm"] = plan.CLIState{Installed: []version.V{b}, Active: &b, Available: []version.V{a, b, c}}
	if v := view(newTestModel(t, Deps{Config: cfg}, st)); !strings.Contains(v, "major 4.0.1 available") {
		t.Fatalf("major not shown:\n%s", v)
	}
}

func TestScrollKeepsCursorVisible(t *testing.T) {
	d, st := kubectlInstalled(t)
	var idx []krew.IndexEntry
	for i := range 100 {
		idx = append(idx, krew.IndexEntry{Name: fmt.Sprintf("plugin-%03d", i), Description: "does things"})
	}
	m := update(t, newTestModel(t, d, st), krewIndexMsg{entries: idx})
	m = press(t, m, "tab")
	for range 60 {
		m = press(t, m, "j")
	}
	v := view(m)
	if !strings.Contains(v, "plugin-060") || strings.Contains(v, "plugin-000") {
		t.Fatalf("cursor row not scrolled into view:\n%s", v)
	}
}

func TestViewFitsWindow(t *testing.T) {
	d, st := kubectlInstalled(t)
	d.FirstRun = true
	d.Adopted = []string{"cli:kubectl"}
	st.CLIs["kubectl"] = plan.CLIState{Conflicts: []string{"/a/very/long/path/that/goes/on/and/on/and/on/and/on/bin/kubectl"}}
	var idx []krew.IndexEntry
	for i := range 100 {
		idx = append(idx, krew.IndexEntry{Name: fmt.Sprintf("plugin-with-a-rather-long-name-%03d", i), Description: strings.Repeat("long description ", 10)})
	}
	for _, size := range [][2]int{{80, 24}, {120, 30}, {60, 15}, {200, 50}} {
		m := newTestModel(t, d, st)
		m = update(t, m, tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		m = update(t, m, krewIndexMsg{entries: idx})
		for tab := range 4 {
			for _, extra := range [][]string{nil, {"?"}, {"a"}} {
				mm := press(t, m, extra...)
				v := view(mm)
				lines := strings.Split(v, "\n")
				if size == [2]int{80, 24} && len(extra) == 1 && extra[0] == "?" && !strings.Contains(v, "press any key to close") {
					t.Fatalf("80x24 tab %d: help clipped:\n%s", tab, plain(v))
				}
				if len(lines) > size[1] {
					t.Fatalf("%dx%d tab %d %v: %d lines", size[0], size[1], tab, extra, len(lines))
				}
				for _, l := range lines {
					if w := lipgloss.Width(l); w > size[0] {
						t.Fatalf("%dx%d tab %d %v: line width %d > %d: %q", size[0], size[1], tab, extra, w, size[0], l)
					}
				}
			}
			m = press(t, m, "tab")
		}
	}

	// First run with an adopted system copy: fits, with no adopted label.
	sd, sst := systemState(t)
	v := plain(view(newTestModel(t, sd, sst)))
	lines := strings.Split(v, "\n")
	if len(lines) > 24 {
		t.Fatalf("first run: %d lines", len(lines))
	}
	for _, l := range lines {
		if w := lipgloss.Width(l); w > 80 {
			t.Fatalf("first run: line width %d: %q", w, l)
		}
	}
	if strings.Contains(v, "adopted") || !strings.Contains(v, "will install 3.19.2") {
		t.Fatalf("first run at 80x24:\n%s", v)
	}
}

func TestTickNewCLIChecksVersions(t *testing.T) {
	d, st := kubectlInstalled(t)
	var observed []*config.Config
	d.Observe = func(_ context.Context, cfg *config.Config) plan.State {
		observed = append(observed, cfg)
		return st
	}
	m := newTestModel(t, d, st)
	m = moveTo(t, m, "stern")
	nm, cmd := m.Update(key("space"))
	m = nm.(Model)
	if cmd == nil {
		t.Fatal("ticking a CLI without release data did not re-observe")
	}
	if !m.loading {
		t.Fatal("not loading after the tick")
	}
	r, _ := m.currentRow()
	if got := r.cells[2].text; got != "checking..." {
		t.Fatalf("status while checking = %q, want checking...", got)
	}
	runCmd(cmd)
	if len(observed) != 1 {
		t.Fatalf("observe calls = %d", len(observed))
	}
	if _, ok := observed[0].CLIs["stern"]; !ok {
		t.Fatal("re-observe did not use the draft with stern")
	}
	// Ticking something whose releases are known does not re-observe.
	m = moveTo(t, update(t, m, stateMsg{seq: m.obsSeq, st: st}), "kubectl")
	m = press(t, m, "space")
	if _, cmd := m.Update(key("space")); cmd != nil {
		t.Fatal("re-ticking a pinned CLI re-observed")
	}
}

func TestAutoTickedHelmChecksVersions(t *testing.T) {
	d, st := kubectlInstalled(t)
	m := press(t, newTestModel(t, d, st), "tab", "tab", "a")
	m = typeText(t, m, "jetstack")
	m = press(t, m, "tab")
	m = typeText(t, m, "https://charts.jetstack.io")
	nm, cmd := m.Update(key("enter"))
	if cmd == nil || !nm.(Model).loading {
		t.Fatal("auto-ticked helm did not trigger a version check")
	}
}

// runCmd runs a command and any batch it returns, one level deep.
func runCmd(cmd tea.Cmd) {
	if b, ok := cmd().(tea.BatchMsg); ok {
		for _, c := range b {
			if c != nil {
				c()
			}
		}
	}
}

func TestAddErrorSurvivesBlink(t *testing.T) {
	d, st := kubectlInstalled(t)
	m := press(t, newTestModel(t, d, st), "tab", "tab", "a", "enter", "enter")
	if !strings.Contains(view(m), "a name is required") {
		t.Fatalf("no error:\n%s", view(m))
	}
	m = update(t, m, struct{}{}) // any non-key message, e.g. a cursor blink
	if !strings.Contains(view(m), "a name is required") {
		t.Fatalf("error vanished on a non-key message:\n%s", view(m))
	}
}

func TestAddRejectsURLWithoutHost(t *testing.T) {
	d, st := kubectlInstalled(t)
	m := press(t, newTestModel(t, d, st), "tab", "tab", "a")
	m = typeText(t, m, "x")
	m = press(t, m, "tab")
	m = typeText(t, m, "https://")
	m = press(t, m, "enter")
	if m.mode != modeAdd || !strings.Contains(view(m), "host") {
		t.Fatalf("URL without host accepted:\n%s", view(m))
	}
}

func TestHelpFitsWithBanner(t *testing.T) {
	d, st := kubectlInstalled(t)
	d.FirstRun = true
	d.Adopted = []string{"cli:kubectl"}
	v := view(press(t, newTestModel(t, d, st), "?"))
	if !strings.Contains(v, "press any key to close") || !strings.Contains(v, "q") {
		t.Fatalf("help clipped at 80x24:\n%s", plain(v))
	}
}

func TestInstalledColumnNewestFirst(t *testing.T) {
	a, b, c := mustV(t, "1.33.1"), mustV(t, "1.34.2"), mustV(t, "1.35.0")
	cfg := &config.Config{Version: 1, CLIs: map[string]config.Policy{"kubectl": pinned(t, "1.34.2")}}
	st := plan.State{CLIs: map[string]plan.CLIState{"kubectl": {Installed: []version.V{a, c, b}, Active: &b}}}
	m := moveTo(t, newTestModel(t, Deps{Config: cfg}, st), "kubectl")
	r, _ := m.currentRow()
	if got := r.cells[1].text; got != "1.34.2, 1.35.0, 1.33.1" {
		t.Fatalf("installed = %q, want active then newest first", got)
	}
}

func TestFirstRunBannerCounts(t *testing.T) {
	for _, c := range []struct {
		adopted []string
		want    string
	}{
		{[]string{"cli:kubectl"}, "First run: found 1 CLI on this machine. Nothing changes until you press s."},
		{[]string{"cli:helm", "cli:kubectl", "krew:neat", "helm-repo:a", "helm-repo:b"},
			"First run: found 2 CLIs, 1 krew plugin and 2 helm repos on this machine. Nothing changes until you press s."},
		{[]string{"cli:helm", "krew:a", "krew:b", "helm-repo:a", "helm-plugin:diff"},
			"First run: found 1 CLI, 2 krew plugins, 1 helm repo and 1 helm plugin on this machine. Nothing changes until you press s."},
		{[]string{"helm-repo:a", "helm-repo:b"}, "First run: found 2 helm repos on this machine. Nothing changes until you press s."},
		{nil, "First run: nothing found on this machine, so a starter set is ticked. Review and press s to apply."},
	} {
		d, st := kubectlInstalled(t)
		d.FirstRun = true
		d.Adopted = c.adopted
		v := flat(view(newTestModel(t, d, st)))
		if !strings.Contains(v, c.want) {
			t.Fatalf("%v: want %q in\n%s", c.adopted, c.want, v)
		}
	}
}

// systemState: helm and kubectl adopted from system copies, nothing managed
// yet; k9s on PATH but not ticked; stern managed with a system copy too.
func systemState(t *testing.T) (Deps, plan.State) {
	h0, h2 := mustV(t, "3.19.0"), mustV(t, "3.19.2")
	s1 := mustV(t, "1.31.0")
	cfg := &config.Config{Version: 1, CLIs: map[string]config.Policy{
		"helm":  {Kind: config.TrackMinor, Major: 3, Minor: 19},
		"stern": {Kind: config.TrackMinor, Major: 1, Minor: 31},
	}}
	st := plan.State{CLIs: map[string]plan.CLIState{
		"helm": {Available: []version.V{h2, h0}, System: &plan.SystemCopy{Path: "/usr/local/bin/helm", Version: &h0}},
		"k9s":  {System: &plan.SystemCopy{Path: "/usr/bin/k9s"}},
		"stern": {Installed: []version.V{s1}, Active: &s1, Available: []version.V{s1},
			System: &plan.SystemCopy{Path: "/usr/bin/stern", Version: &s1}},
	}, HaveHelm: true}
	return Deps{Config: cfg, BinDir: "~/.local/bin", Adopted: []string{"cli:helm"}, FirstRun: true}, st
}

func rowCells(t *testing.T, m Model, name string) []cell {
	t.Helper()
	for _, r := range m.cliRows() {
		if r.name == name {
			return r.cells
		}
	}
	t.Fatalf("no row %s", name)
	return nil
}

func TestSystemCopyStatuses(t *testing.T) {
	d, st := systemState(t)
	m := newTestModel(t, d, st)
	for _, c := range []struct{ name, installed, status string }{
		{"helm", "3.19.0 (system)", "will install 3.19.2 to ~/.local/bin"},
		{"k9s", "(system)", "on PATH, not managed"},
		{"stern", "1.31.0 + system", "up to date"},
		{"argocd", "", ""}, // the description spans the columns
	} {
		cells := rowCells(t, m, c.name)
		if cells[1].text != c.installed || cells[2].text != c.status {
			t.Errorf("%s: INSTALLED %q STATUS %q, want %q %q", c.name, cells[1].text, cells[2].text, c.installed, c.status)
		}
	}
	if c := rowCells(t, m, "k9s")[2]; c.tone != toneDim {
		t.Errorf("k9s tone %v, want dim", c.tone)
	}
	v := plain(view(m))
	for _, want := range []string{"3.19.0 (system)", "will install 3.19.2", "on PATH, not managed", "1 to install"} {
		if !strings.Contains(v, want) {
			t.Fatalf("missing %q:\n%s", want, v)
		}
	}

	// While versions load the target is unknown.
	loading := plan.State{CLIs: map[string]plan.CLIState{"helm": {System: st.CLIs["helm"].System}}}
	m = newTestModel(t, d, loading)
	m.loading = true
	if c := rowCells(t, m, "helm")[2]; c.text != "checking..." {
		t.Fatalf("loading: %q", c.text)
	}

	// No matching release keeps the existing error text.
	st.CLIs["helm"] = plan.CLIState{Available: []version.V{mustV(t, "3.18.0")}, System: st.CLIs["helm"].System}
	if c := rowCells(t, newTestModel(t, d, st), "helm")[2]; c.text != "no release matches 3.19.x" {
		t.Fatalf("no match: %q", c.text)
	}
}

func TestFooterCounts(t *testing.T) {
	// kubectl installed and current, k9s to install.
	d, st := kubectlInstalled(t)
	m := newTestModel(t, d, st)
	if v := plain(view(m)); !strings.Contains(v, " 1 to install · last sync never") || !strings.Contains(keyBar(m), "s apply") {
		t.Fatalf("install:\n%s", v)
	}
	// Unticking kubectl removes it (one tool, however many actions).
	st.CLIs["kubectl"] = plan.CLIState{Installed: []version.V{mustV(t, "1.34.2"), mustV(t, "1.33.0")}, Active: st.CLIs["kubectl"].Active}
	m = press(t, moveTo(t, newTestModel(t, d, st), "kubectl"), "space")
	if v := plain(view(m)); !strings.Contains(v, " 1 to install · 1 to remove · ") {
		t.Fatalf("remove:\n%s", v)
	}
	// An update of a managed tool, a krew plugin and a helm repo to install.
	a, b := mustV(t, "0.50.5"), mustV(t, "0.50.6")
	st.CLIs["k9s"] = plan.CLIState{Installed: []version.V{a}, Active: &a, Available: []version.V{b, a}}
	st.CLIs["kubectl"] = kubectlState(t)
	st.KrewPresent, st.HaveHelm = true, true
	d.Config.Krew.Plugins = []string{"neat"}
	d.Config.Helm.Repos = map[string]string{"x": "https://x.example"}
	if v := plain(view(newTestModel(t, d, st))); !strings.Contains(v, " 1 update · 2 to install · ") {
		t.Fatalf("update:\n%s", v)
	}
	// Plan errors are counted and keep the apply hint; never "nothing to apply".
	d, st = kubectlInstalled(t)
	delete(d.Config.CLIs, "k9s")
	d.Config.Helm.Repos = map[string]string{"x": "https://x.example"}
	if m := newTestModel(t, d, st); !strings.Contains(plain(view(m)), " 1 error · last sync never") ||
		strings.Contains(plain(view(m)), "nothing to apply") || !strings.Contains(keyBar(m), "s apply") {
		t.Fatalf("one error:\n%s", plain(view(m)))
	}
	st.CLIs["k9s"] = plan.CLIState{Err: errors.New("rate limited")}
	d.Config.CLIs["k9s"] = config.Policy{Kind: config.TrackLatest}
	if m := newTestModel(t, d, st); !strings.Contains(plain(view(m)), " 2 errors · last sync never") || !strings.Contains(keyBar(m), "s apply") {
		t.Fatalf("two errors:\n%s", plain(view(m)))
	}
	// Nothing to do.
	d, st = kubectlInstalled(t)
	delete(d.Config.CLIs, "k9s")
	if v := plain(view(newTestModel(t, d, st))); !strings.Contains(v, " nothing to apply · last sync never") {
		t.Fatalf("nothing:\n%s", v)
	}
}

func kubectlState(t *testing.T) plan.CLIState {
	v := mustV(t, "1.34.2")
	return plan.CLIState{Installed: []version.V{v}, Active: &v}
}

// The "will install" status shows the bin dir when it fits and falls back to
// the short form on narrow terminals; rows carry no adopted label.
func TestWillInstallStatusWidths(t *testing.T) {
	d, st := systemState(t)
	m := resize(t, newTestModel(t, d, st), 90, 24)
	var line string
	for _, l := range strings.Split(plain(view(m)), "\n") {
		if strings.Contains(l, " helm ") {
			line = l
		}
	}
	if !strings.Contains(line, "will install 3.19.2 to ~/.local/bin") || strings.Contains(line, "adopted") {
		t.Fatalf("helm row at 90 cols: %q", line)
	}
	m = update(t, m, tea.WindowSizeMsg{Width: 70, Height: 24})
	line = ""
	for _, l := range strings.Split(plain(view(m)), "\n") {
		if strings.Contains(l, " helm ") {
			line = l
		}
	}
	if !strings.Contains(line, "will install 3.19.2") || strings.Contains(line, "to ~/") {
		t.Fatalf("helm row at 70 cols: %q", line)
	}
}

// On a first run the detected selection is not saved yet, but the user has
// not changed anything: q quits without asking. A change in the session
// still asks.
func TestFirstRunQuitWithoutEditsDoesNotAsk(t *testing.T) {
	d, st := kubectlInstalled(t)
	d.FirstRun = true
	d.Adopted = []string{"cli:kubectl"}
	m := newTestModel(t, d, st)
	if _, cmd := m.Update(key("q")); cmd == nil || !isQuit(cmd) {
		t.Fatalf("q on an untouched first run did not quit:\n%s", view(m))
	}
	m = press(t, moveTo(t, m, "kubectl"), "space")
	nm, cmd := m.Update(key("q"))
	if cmd != nil && isQuit(cmd) {
		t.Fatal("q after an edit quit without asking")
	}
	if !strings.Contains(view(nm.(Model)), "Discard changes? [y/N]") {
		t.Fatalf("no discard prompt after an edit:\n%s", view(nm.(Model)))
	}
}
