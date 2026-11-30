package tui

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/Andr0id88/kgear/internal/apply"
	"github.com/Andr0id88/kgear/internal/config"
	"github.com/Andr0id88/kgear/internal/plan"
	"github.com/Andr0id88/kgear/internal/version"
)

// withTheme switches m to the named theme, as T would.
func withTheme(m Model, name string) Model {
	m.theme = name
	m.restyle()
	return m
}

func TestResolveTheme(t *testing.T) {
	for _, c := range []struct {
		flag, env, saved, noColor string
		want                      string
		notice                    bool
	}{
		{"", "", "", "", ThemeKgear, false},
		{"", "", ThemeMono, "", ThemeMono, false},
		{"", ThemeTerminal, ThemeMono, "", ThemeTerminal, false},
		{ThemeMono, ThemeTerminal, ThemeKgear, "", ThemeMono, false},
		{ThemeKgear, ThemeTerminal, ThemeTerminal, "1", ThemeMono, false},
		{"", "", "", "anything", ThemeMono, false},
		{"", "", "neon", "", ThemeKgear, true},
		{"", "", "ditty" + "bag", "", ThemeKgear, true}, // the default before the rename
	} {
		got, notice, err := ResolveTheme(c.flag, c.env, c.saved, c.noColor)
		if err != nil || got != c.want || (notice != "") != c.notice {
			t.Errorf("%+v: %q %q %v", c, got, notice, err)
		}
	}
	for _, c := range [][2]string{{"neon", ""}, {"", "neon"}} {
		if _, _, err := ResolveTheme(c[0], c[1], "", ""); err == nil {
			t.Errorf("%v accepted", c)
		}
	}
}

// T cycles kgear, terminal, mono at once and saves in the background;
// a failed save is reported and the theme stays switched.
func TestThemeKey(t *testing.T) {
	d, st := kubectlInstalled(t)
	var saved []string
	var fail error
	d.SaveTheme = func(name string) error { saved = append(saved, name); return fail }
	m := newTestModel(t, d, st)
	for _, want := range []string{ThemeTerminal, ThemeMono, ThemeKgear} {
		m = pressDrive(t, m, "T")
		if m.theme != want || m.sty.th.name != want || m.status != "theme: "+want {
			t.Fatalf("T: theme %s styles %s status %q, want %s", m.theme, m.sty.th.name, m.status, want)
		}
	}
	if strings.Join(saved, ",") != "terminal,mono,kgear" {
		t.Fatalf("saved %v", saved)
	}
	fail = errors.New("disk full")
	if m = pressDrive(t, m, "T"); m.theme != ThemeTerminal || !strings.Contains(m.status, "not saved: disk full") {
		t.Fatalf("failed save: theme %s status %q", m.theme, m.status)
	}
	// NO_COLOR: mono, and T says why nothing changes.
	d.NoColor, d.Theme = true, ThemeKgear
	saved = nil
	m = newTestModel(t, d, st)
	if m.theme != ThemeMono {
		t.Fatalf("NO_COLOR theme %s", m.theme)
	}
	if m = pressDrive(t, m, "T"); m.theme != ThemeMono || m.status != "NO_COLOR is set; themes are off" || saved != nil {
		t.Fatalf("T with NO_COLOR: %s %q %v", m.theme, m.status, saved)
	}
	// The start theme and a notice from the command.
	d.NoColor, d.Theme, d.Notice = false, ThemeTerminal, "ui.yaml ignored: bad"
	if m = newTestModel(t, d, st); m.theme != ThemeTerminal || !strings.Contains(view(m), "ui.yaml ignored") {
		t.Fatalf("start theme %s:\n%s", m.theme, plain(view(m)))
	}
}

var sgrRe = regexp.MustCompile(`\x1b\[([0-9;:]*)m`)

// sgrColours lists the colour parameters of every SGR sequence in s, as
// "38;2", "48;5;n", "31" and so on.
func sgrColours(s string) []string {
	var out []string
	for _, m := range sgrRe.FindAllStringSubmatch(s, -1) {
		ps := strings.FieldsFunc(m[1], func(r rune) bool { return r == ';' || r == ':' })
		for i := 0; i < len(ps); i++ {
			n, _ := strconv.Atoi(ps[i])
			switch {
			case (n == 38 || n == 48 || n == 58) && i+1 < len(ps) && ps[i+1] == "2":
				out = append(out, ps[i]+";2")
				i += 4
			case (n == 38 || n == 48 || n == 58) && i+2 < len(ps) && ps[i+1] == "5":
				out = append(out, ps[i]+";5;"+ps[i+2])
				i += 2
			case n >= 30 && n <= 49, n >= 90 && n <= 107:
				out = append(out, ps[i])
			}
		}
	}
	return out
}

// allScreens renders every screen of the frame test in theme th.
func allScreens(t *testing.T, th string, fn func(what, out string)) {
	t.Helper()
	d, st := kubectlInstalled(t)
	d.FirstRun = true
	d.Adopted = []string{"cli:kubectl"}
	for _, size := range [][2]int{{60, 15}, {80, 24}, {150, 40}} {
		for _, ms := range modeSetups {
			m := withTheme(ms.setup(t, resize(t, newTestModel(t, d, st), size[0], size[1])), th)
			fn(fmt.Sprintf("%v %s", size, ms.name), view(m))
		}
		for _, hs := range healthSetups {
			m := withTheme(hs.setup(t, resize(t, healthScreenModel(t), size[0], size[1])), th)
			fn(fmt.Sprintf("%v %s", size, hs.name), view(m))
		}
		for _, hs := range homeSetups {
			m := withTheme(resize(t, hs.setup(t), size[0], size[1]), th)
			fn(fmt.Sprintf("%v %s", size, hs.name), view(m))
		}
		// The filter input and the add dialog draw text inputs.
		m := withTheme(typeText(t, press(t, resize(t, newTestModel(t, d, st), size[0], size[1]), "/"), "ku"), th)
		fn(fmt.Sprintf("%v filter typed", size), view(m))
	}
}

// mono draws no colour at all.
func TestMonoHasNoColour(t *testing.T) {
	allScreens(t, ThemeMono, func(what, out string) {
		if c := sgrColours(out); len(c) > 0 {
			t.Fatalf("%s: colour codes %v in mono", what, c)
		}
		if !strings.Contains(out, "\x1b[7m") && !strings.Contains(out, ";7m") && !strings.Contains(out, "[7;") && !strings.Contains(out, ";7;") {
			t.Fatalf("%s: no reverse video in mono (the active tab)", what)
		}
	})
}

// terminal uses only the 16 ANSI colours.
func TestTerminalUsesSixteenColours(t *testing.T) {
	allScreens(t, ThemeTerminal, func(what, out string) {
		for _, c := range sgrColours(out) {
			if strings.HasSuffix(c, ";2") {
				t.Fatalf("%s: truecolor %s in terminal", what, c)
			}
			if strings.Contains(c, ";5;") {
				if n, _ := strconv.Atoi(c[strings.LastIndex(c, ";")+1:]); n > 15 {
					t.Fatalf("%s: 256-colour %s in terminal", what, c)
				}
			}
		}
	})
}

// Every status has a glyph in the column before the marker, from the same
// value as its text.
func TestStatusGlyphs(t *testing.T) {
	v1, v2, v3 := mustV(t, "1.0.0"), mustV(t, "1.1.0"), mustV(t, "2.0.0")
	cfg := &config.Config{Version: 1, CLIs: map[string]config.Policy{
		"helm":    {Kind: config.TrackLatest}, // installed, newer available
		"k9s":     {Kind: config.TrackLatest}, // to install
		"kubectl": {Kind: config.TrackLatest}, // up to date
		"stern":   {Kind: config.TrackLatest}, // error
		"kind":    {Kind: config.TrackLatest},
	}}
	st := plan.State{CLIs: map[string]plan.CLIState{
		"helm":    {Installed: []version.V{v1}, Active: &v1, Available: []version.V{v2, v1}},
		"k9s":     {Available: []version.V{v1}},
		"kubectl": {Installed: []version.V{v2}, Active: &v2, Available: []version.V{v2}},
		"stern":   {Err: errors.New("boom")},
		"kind":    {Installed: []version.V{v1}, Active: &v1, Available: []version.V{v3, v1}},
		"argocd":  {Installed: []version.V{v1}, Active: &v1}, // installed, not in config
	}}
	m := newTestModel(t, Deps{Config: cfg}, st)
	m = press(t, moveTo(t, m, "argocd"), "space", "space") // ticked and unticked again: removed on apply
	v := plain(view(resize(t, m, 150, 40)))
	for _, c := range []struct{ name, glyph, text string }{
		{"helm", "↑", "1.1.0 available"},
		{"k9s", "+", "will install 1.0.0"},
		{"kubectl", "✓", "up to date"},
		{"stern", "!", "error: boom"},
		{"kind", "↑", "major 2.0.0 available"},
		{"argocd", "-", "removed on apply"},
		{"flux", "·", ""},
	} {
		var line string
		for _, l := range strings.Split(v, "\n") {
			if strings.Contains(l, " "+c.name+" ") || strings.Contains(l, " "+c.name+"*") {
				line = l
			}
		}
		marker := strings.IndexAny(line, "●○✗")
		if marker < 0 {
			t.Fatalf("%s: no row:\n%s", c.name, v)
		}
		if r := []rune(line[:marker]); len(r) < 2 || string(r[len(r)-2]) != c.glyph || r[len(r)-1] != ' ' {
			t.Errorf("%s: glyph before the marker in %q, want %s", c.name, line, c.glyph)
		}
		if !strings.Contains(line, c.text) {
			t.Errorf("%s: %q has no %q", c.name, line, c.text)
		}
	}
	for mk := markOK; mk <= markChecking; mk++ {
		if g := mk.glyph(); lipgloss.Width(g.text) != 1 {
			t.Errorf("mark %d glyph %q is not one cell", mk, g.text)
		}
	}
}

// An uninstalled, unticked CLI shows its description across the columns,
// dim, and the filter finds it by that text.
func TestUninstalledRowsShowDescription(t *testing.T) {
	d, st := kubectlInstalled(t)
	m := resize(t, newTestModel(t, d, st), 120, 30)
	tool, _ := m.d.Catalog.Get("argocd")
	if tool.Description == "" {
		t.Fatal("argocd has no catalog description")
	}
	var r row
	for _, x := range m.cliRows() {
		if x.name == "argocd" {
			r = x
		}
	}
	if r.span.text != tool.Description || r.span.tone != toneDim || r.cells[0].text != "" || r.cells[1].text != "" || r.statusGlyph().text != "·" {
		t.Fatalf("argocd row %+v", r)
	}
	head := tool.Description[:min(20, len(tool.Description))]
	if l := rowLine(plain(view(m)), "argocd"); !strings.Contains(l, head) || strings.Contains(l, "not installed") {
		t.Fatalf("argocd line %q", l)
	}
	// Ticked or present rows keep their statuses.
	if l := rowLine(plain(view(m)), "k9s"); !strings.Contains(l, "will install") {
		t.Fatalf("k9s line %q", l)
	}
	// The filter matches the description that is shown.
	word := strings.Fields(tool.Description)[len(strings.Fields(tool.Description))-1]
	m = press(t, typeText(t, press(t, m, "/"), word), "enter")
	found := false
	for _, x := range m.visibleRows() {
		found = found || x.name == "argocd"
	}
	if !found {
		t.Fatalf("filter %q does not find argocd", word)
	}
}

// The active tab is a pill (reverse in mono), section rules run to the
// panel's inner edge, and blank lines part the sections when there is room.
func TestPillAndRulesInMono(t *testing.T) {
	d, st := systemState(t)
	d.FirstRun = false
	m := withTheme(resize(t, newTestModel(t, d, st), 120, 30), ThemeMono)
	raw := view(m)
	lines := strings.Split(plain(raw), "\n")
	if !strings.HasPrefix(lines[1], "╭ Home ── CLIs 2 ──") {
		t.Fatalf("top border %q", lines[1])
	}
	pill := m.sty.tabActive.Render(" CLIs ")
	if !strings.Contains(raw, pill) || !strings.Contains(pill, "7") {
		t.Fatalf("active tab not reversed: %q", pill)
	}
	l := m.layout()
	sep := l.sepX()
	for _, title := range []string{"MANAGED 2", "ON THIS SYSTEM 1", "AVAILABLE"} {
		i := lineIndex(strings.Join(lines, "\n"), title)
		if i < 0 {
			t.Fatalf("no %s:\n%s", title, strings.Join(lines, "\n"))
		}
		r := []rune(lines[i])
		// │ pad title ───── pad │ (separator)
		if string(r[sep-2:sep+1]) != "─ │" || string(r[1:3]) != "  " {
			t.Fatalf("%s rule does not reach the inner edge: %q", title, lines[i])
		}
		if title != "MANAGED 2" && strings.TrimSpace(strings.Trim(string([]rune(lines[i-1])[:sep]), "│ ")) != "" {
			t.Fatalf("no blank line before %s: %q", title, lines[i-1])
		}
	}
	if first := lineIndex(strings.Join(lines, "\n"), "MANAGED 2"); !strings.Contains(lines[first-1], "TOOL") {
		t.Fatalf("something between the titles and the first section: %q", lines[first-1])
	}
	// 80x24: no blank lines between sections.
	v := plain(view(resize(t, m, 80, 24)))
	if i := lineIndex(v, "ON THIS SYSTEM"); strings.TrimSpace(strings.Trim(strings.Split(v, "\n")[i-1], "│ ")) == "" {
		t.Fatalf("blank line at 80x24:\n%s", v)
	}
	// A click on the blank line selects nothing.
	before := m.cursor
	gy := lineIndex(strings.Join(lines, "\n"), "ON THIS SYSTEM") - 1
	if m = update(t, m, click(l.x+l.rows.x+8, gy)); m.cursor != before {
		t.Fatal("click on the gap moved the cursor")
	}
}

// Clicks: the marker toggles; the glyph and the name only select.
func TestMouseGlyphColumn(t *testing.T) {
	d, st := systemState(t)
	for _, size := range [][2]int{{60, 15}, {80, 24}, {150, 40}} {
		m := resize(t, newTestModel(t, d, st), size[0], size[1])
		x, y := screenPos(t, m, "stern") // the name
		m = update(t, m, click(x-4, y))  // the glyph
		if r, _ := m.currentRow(); r.name != "stern" || !r.ticked || len(m.undo) != 0 {
			t.Fatalf("%v: glyph click: %s ticked %v", size, r.name, r.ticked)
		}
		if l := m.layout(); x-4 != l.x+l.rows.x+markerX-2 {
			t.Fatalf("%v: glyph at %d, layout says %d", size, x-4, l.x+l.rows.x+markerX-2)
		}
		m = update(t, m, click(x-2, y)) // the marker
		if r, _ := m.currentRow(); r.name != "stern" || r.ticked {
			t.Fatalf("%v: marker click did not untick", size)
		}
	}
	// Below a section gap the rows are still where they are drawn: k9s
	// (ON THIS SYSTEM) and argocd (AVAILABLE) follow blank lines.
	for _, size := range [][2]int{{120, 30}, {330, 80}} {
		m := resize(t, newTestModel(t, d, st), size[0], size[1])
		if !m.entries(m.visibleRows())[3].gap && !m.entries(m.visibleRows())[4].gap {
			t.Fatalf("%v: no section gap to test across", size)
		}
		for _, name := range []string{"k9s", "argocd"} {
			x, y := screenPos(t, m, name)
			m = update(t, m, click(x+1, y)) // the name selects
			if r, _ := m.currentRow(); r.name != name || r.ticked {
				t.Fatalf("%v: click on %s selected %s ticked %v", size, name, r.name, r.ticked)
			}
			m = update(t, m, click(x-2, y)) // the marker ticks
			if r, _ := m.currentRow(); r.name != name || !r.ticked {
				t.Fatalf("%v: marker click on %s: %s ticked %v", size, name, r.name, r.ticked)
			}
		}
	}
}

// The details pane lists the versions: active ●, installed ○, then the
// newest releases that are not installed.
func TestDetailsVersions(t *testing.T) {
	a, b, c, pre := mustV(t, "1.34.2"), mustV(t, "1.33.0"), mustV(t, "1.35.0"), mustV(t, "1.36.0-rc.1")
	d, st := kubectlInstalled(t)
	st.CLIs["kubectl"] = plan.CLIState{Installed: []version.V{a, b}, Active: &a, Available: []version.V{pre, c, a, b, mustV(t, "1.34.1")}}
	m := moveTo(t, resize(t, newTestModel(t, d, st), 150, 40), "kubectl")
	v := paneText(m)
	for _, want := range []string{"versions ● 1.34.2 active · stable ○ 1.33.0 stable", "available 1.35.0 stable 1.34.1 stable", "keys space untick enter pick a version p change policy"} {
		if !strings.Contains(v, want) {
			t.Fatalf("missing %q:\n%s", want, plain(view(m)))
		}
	}
	if strings.Contains(v, "1.36.0-rc.1") {
		t.Fatal("prerelease listed")
	}
	// Nothing known: nothing listed beyond the installed ones.
	st.CLIs["kubectl"] = plan.CLIState{Installed: []version.V{a}, Active: &a}
	if v := paneText(moveTo(t, resize(t, newTestModel(t, d, st), 150, 40), "kubectl")); strings.Contains(v, "available 1") {
		t.Fatalf("releases invented:\n%s", v)
	}
}

// paneText is the details pane's text as one line of words.
func paneText(m Model) string {
	l := m.layout()
	var pane []string
	for _, line := range strings.Split(plain(view(m)), "\n") {
		if r := []rune(line); len(r) >= l.x+l.details.x+l.details.w {
			pane = append(pane, string(r[l.x+l.details.x:l.x+l.details.x+l.details.w]))
		}
	}
	return flat(strings.Join(pane, "\n"))
}

// Keys are badges: on a background in colour, bracketed in mono.
func TestKeyBadges(t *testing.T) {
	d, st := kubectlInstalled(t)
	m := moveTo(t, newTestModel(t, d, st), "kubectl")
	raw := strings.Split(view(m), "\n")[23]
	if !strings.Contains(raw, m.sty.badge.Render(" space ")) || !strings.Contains(m.sty.badge.Render("x"), "48;") {
		t.Fatalf("no badge in %q", raw)
	}
	mono := withTheme(m, ThemeMono)
	if bar := strings.Split(plain(view(mono)), "\n")[23]; !strings.Contains(bar, "[space] untick  [enter] versions") || !strings.HasSuffix(strings.TrimRight(bar, " "), "[?] help") {
		t.Fatalf("mono bar %q", bar)
	}
	for _, size := range [][2]int{{60, 15}, {80, 24}} {
		for _, th := range Themes {
			bar := strings.Split(plain(view(withTheme(resize(t, m, size[0], size[1]), th))), "\n")[size[1]-1]
			if lipgloss.Width(bar) > size[0] || !strings.Contains(bar, "help") {
				t.Fatalf("%s %v bar %q", th, size, bar)
			}
		}
	}
}

// A tab with no rows says what it is for and which key adds something.
func TestEmptyStates(t *testing.T) {
	d, st := kubectlInstalled(t)
	m := press(t, newTestModel(t, d, st), fmt.Sprint(tabRepos+1))
	v := plain(view(m))
	i := lineIndex(v, "press  a  to add a repository")
	if i < 0 || lineIndex(v, "No Helm repositories yet.") != i-1 {
		t.Fatalf("no empty state:\n%s", v)
	}
	l := strings.Split(v, "\n")[i]
	lead := len(l) - len(strings.TrimLeft(l, "│ "))
	if lead < 10 || i < 8 {
		t.Fatalf("empty state not centred (%d, line %d):\n%s", lead, i, v)
	}
}

// resultModel runs the result screen of a plan of several actions with
// the given outcome: done and failed by action index, the rest not run.
func resultModel(t *testing.T, done, failed []int, cancelled bool) Model {
	t.Helper()
	d, st := kubectlInstalled(t)
	m := press(t, moveTo(t, newTestModel(t, d, st), "kubectl"), "space", "s", "y")
	acts := m.run.plan.Actions
	if len(acts) < 3 {
		t.Fatalf("plan too small: %v", acts)
	}
	var res apply.Result
	for _, i := range done {
		res.Done = append(res.Done, acts[i])
	}
	for _, i := range failed {
		res.Failed = append(res.Failed, apply.Failure{Action: acts[i], Err: errors.New("boom")})
	}
	m.run.cancelled = cancelled
	return update(t, m, applyDoneMsg{res: res})
}

// The result banner and the header agree, and never claim success that did
// not happen: all done is ok, a cancel or a step not run is a warning,
// some failed is a warning, nothing done and something failed is an error.
func TestResultOutcome(t *testing.T) {
	all := func(m Model) []int {
		var out []int
		for i := range m.run.plan.Actions {
			out = append(out, i)
		}
		return out
	}
	base := resultModel(t, nil, nil, false)
	n := len(base.run.plan.Actions)
	for _, c := range []struct {
		name             string
		done, failed     []int
		cancelled        bool
		style            func(styles) lipgloss.Style
		glyph, text      string
		header, noHeader string
	}{
		{"all done", all(base), nil, false, func(s styles) lipgloss.Style { return s.headOK }, "✓", fmt.Sprintf("Done: %d changes, 0 failed", n), fmt.Sprintf("%d changes", n), "not run"},
		{"cancelled", []int{0}, nil, true, func(s styles) lipgloss.Style { return s.headWarn }, "!", fmt.Sprintf("Stopped: 1 change, 0 failed, %d not run", n-1), "cancelled", "failed"},
		{"some failed", all(base)[1:], []int{0}, false, func(s styles) lipgloss.Style { return s.headWarn }, "!", fmt.Sprintf("Done: %d changes, 1 failed", n-1), "1 failed", "not run"},
		{"all failed", nil, all(base), false, func(s styles) lipgloss.Style { return s.headErr }, "✗", fmt.Sprintf("Failed: 0 changes, %d failed", n), fmt.Sprintf("%d failed", n), "not run"},
	} {
		m := resultModel(t, c.done, c.failed, c.cancelled)
		v := plain(view(m))
		want := c.style(m.sty).Render(" " + c.glyph + " " + c.text + " ")
		if !strings.Contains(view(m), want) {
			t.Errorf("%s: banner %q not in\n%s", c.name, c.glyph+" "+c.text, v)
		}
		head := strings.Split(v, "\n")[0]
		if !strings.Contains(head, c.header) || strings.Contains(head, c.noHeader) {
			t.Errorf("%s: header %q, want %q and no %q", c.name, head, c.header, c.noHeader)
		}
	}
}

// A status has one severity: its glyph is in the tone of its text, apart
// from neutral text, whose glyph keeps the mark's own tone.
func TestGlyphToneFollowsText(t *testing.T) {
	cfg := &config.Config{Version: 1, CLIs: map[string]config.Policy{
		"kubectl": {Kind: config.TrackLatest}, // a conflict: needs attention
		"helm":    {Kind: config.TrackLatest}, // releases not checked
		"k9s":     {Kind: config.TrackLatest}, // will install: neutral text
	}}
	st := plan.State{CLIs: map[string]plan.CLIState{
		"kubectl": {Conflicts: []string{"/usr/local/bin/kubectl"}},
		"helm":    {},
		"k9s":     {Available: []version.V{mustV(t, "0.50.6")}},
	}}
	m := newTestModel(t, Deps{Config: cfg}, st)
	for _, c := range []struct {
		name         string
		glyph        string
		text, glyph2 tone
	}{
		{"kubectl", "!", toneWarn, toneWarn},
		{"helm", "·", toneDim, toneDim},
		{"k9s", "+", toneText, toneAccent},
	} {
		for _, r := range m.cliRows() {
			if r.name != c.name {
				continue
			}
			g := r.statusGlyph()
			if g.text != c.glyph || r.cells[2].tone != c.text || g.tone != c.glyph2 {
				t.Errorf("%s: glyph %q tone %v, text tone %v; want %q %v %v", c.name, g.text, g.tone, r.cells[2].tone, c.glyph, c.glyph2, c.text)
			}
		}
	}
}

// The keys block names what c copies for the row, as c does it.
func TestDetailsCopyLabel(t *testing.T) {
	d, st := kubectlInstalled(t)
	d.BinDir = "~/.local/bin"
	m := resize(t, newTestModel(t, d, st), 150, 40)
	if v := paneText(moveTo(t, m, "argocd")); !strings.Contains(v, "c copy name") {
		t.Errorf("argocd (not installed) pane has no copy name:\n%s", v)
	}
	for _, c := range []struct{ name, what, text string }{
		{"argocd", "name", "argocd"},
		{"kubectl", "path", "~/.local/bin/kubectl"},
	} {
		r, _ := moveTo(t, m, c.name).currentRow()
		if text, what := m.copyTarget(r); text != c.text || what != c.what || m.copyText(r) != text {
			t.Errorf("%s: copy %q (%s), want %q (%s)", c.name, text, what, c.text, c.what)
		}
	}
}

// A tab whose state could not be read shows the error, not an empty-state
// hint that would suggest there is simply nothing yet.
func TestNoEmptyStateUnderAnError(t *testing.T) {
	d, st := kubectlInstalled(t)
	st.HelmErr = errors.New("helm repo list: exit status 1")
	st.KrewErr = errors.New("krew: exit status 1")
	m := newTestModel(t, d, st)
	for _, tab := range []string{fmt.Sprint(tabKrew + 1), fmt.Sprint(tabRepos + 1), fmt.Sprint(tabPlugins + 1)} {
		v := plain(view(press(t, m, tab)))
		if !strings.Contains(v, "exit status 1") || strings.Contains(v, "press  a  to add a repository") || strings.Contains(v, "press  r ") {
			t.Fatalf("tab %s:\n%s", tab, v)
		}
	}
}

// Quick T presses never save in parallel: one save runs at a time and the
// file ends on the last theme chosen.
func TestThemeSavesSerialised(t *testing.T) {
	d, st := kubectlInstalled(t)
	var saved []string
	d.SaveTheme = func(name string) error { saved = append(saved, name); return nil }
	m := newTestModel(t, d, st)
	var cmds []tea.Cmd
	for range 3 {
		var cmd tea.Cmd
		m, cmd = pressCmd(t, m, "T")
		if cmd != nil {
			cmds = append(cmds, cmd)
		}
	}
	if len(cmds) != 1 || m.theme != ThemeKgear {
		t.Fatalf("%d saves started at once; theme %s", len(cmds), m.theme)
	}
	// The first save ends; the one queued meanwhile writes the latest.
	for len(cmds) > 0 {
		msg := cmds[0]()
		cmds = cmds[1:]
		nm, next := m.Update(msg)
		m = nm.(Model)
		if next != nil {
			cmds = append(cmds, next)
		}
	}
	if len(saved) != 2 || saved[0] != ThemeTerminal || saved[1] != ThemeKgear {
		t.Fatalf("saved %v, want terminal then kgear", saved)
	}
}
