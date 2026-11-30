package tui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"charm.land/lipgloss/v2"

	"github.com/Andr0id88/kgear/internal/config"
	"github.com/Andr0id88/kgear/internal/plan"
	"github.com/Andr0id88/kgear/internal/version"
)

// The tabs, in order. Home is a summary, not a table: it has no rows.
const (
	tabHome = iota
	tabCLIs
	tabKrew
	tabRepos
	tabPlugins
	tabHealth
	numTabs
)

// tabNames and tabShort label the tabs; the short names are used when the
// full ones do not fit. A new tab is one entry in each.
var (
	tabNames = []string{"Home", "CLIs", "Krew plugins", "Helm repos", "Helm plugins", "Health"}
	tabShort = []string{"Home", "CLIs", "Krew", "Repos", "Plugins", "Health"}
)

// kind is what a row manages; it matches the tab it lives on. The Health
// tab's rows (checks and the cron row) manage nothing and are not ticked.
type kind int

const (
	kindCLI kind = iota
	kindKrew
	kindRepo
	kindPlugin
	kindCheck
	kindCron
)

// itemKey names one manageable thing across all tabs.
type itemKey struct {
	kind kind
	name string
}

// tone is the colour role of a piece of text.
type tone int

const (
	toneFaint tone = iota
	toneDim
	toneText
	toneAccent
	toneOK
	toneWarn
	toneErr
)

func (s styles) tone(t tone) lipgloss.Style {
	switch t {
	case toneFaint:
		return s.faint
	case toneDim:
		return s.dim
	case toneAccent:
		return s.accent
	case toneOK:
		return s.ok
	case toneWarn:
		return s.warn
	case toneErr:
		return s.err
	}
	return s.text
}

// cell is one column of a row. short, if set, replaces text when text does
// not fit the column but short does. A status cell carries its mark: the
// glyph of the status column is drawn from the same value as the text.
type cell struct {
	text  string
	tone  tone
	short string
	mark  mark
}

// mark is what a status means at a glance; the glyph column draws it.
type mark int

const (
	markNone     mark = iota // state unknown: no glyph
	markOK                   // up to date, installed, added
	markUpdate               // a newer release is available
	markAdd                  // apply installs, adds or switches it
	markRemove               // apply removes it
	markAlert                // an error, or it needs attention
	markIdle                 // nothing to do
	markChecking             // being looked up
)

// glyph is the mark's one-cell glyph and its tone.
func (k mark) glyph() cell {
	switch k {
	case markOK:
		return cell{text: "✓", tone: toneOK}
	case markUpdate:
		return cell{text: "↑", tone: toneWarn}
	case markAdd:
		return cell{text: "+", tone: toneAccent}
	case markRemove:
		return cell{text: "-", tone: toneErr}
	case markAlert:
		return cell{text: "!", tone: toneErr}
	case markIdle:
		return cell{text: "·", tone: toneFaint}
	case markChecking:
		return cell{text: "…", tone: toneDim}
	}
	return cell{}
}

// row is one line of a tab.
type row struct {
	key     itemKey
	name    string
	ticked  bool
	section int    // index into the tab's sectionTitles
	desc    string // shown on the message line when the cursor is on the row
	cells   []cell
	// glyph, when set, is the status glyph of a row without a status cell
	// (a Health row); such rows have no tick marker.
	glyph cell
	// span, when set, is drawn across all the columns after the name (an
	// uninstalled CLI's description); the cells are blank then.
	span cell
}

// statusCell is the index of the STATUS cell of a row of kind k, or -1.
func statusCell(k kind) int {
	switch k {
	case kindCLI:
		return 2
	case kindKrew, kindPlugin:
		return 1
	case kindRepo:
		return 0
	}
	return -1
}

// statusGlyph is the glyph column of r: its own glyph, else its status
// cell's mark.
func (r row) statusGlyph() cell {
	if r.glyph.text != "" {
		return r.glyph
	}
	if i := statusCell(r.key.kind); i >= 0 && i < len(r.cells) {
		c := r.cells[i]
		g := c.mark.glyph()
		// One severity per status: the glyph takes the text's tone; neutral
		// text ("will install") leaves the mark's own.
		if g.text != "" && c.tone != toneText {
			g.tone = c.tone
		}
		return g
	}
	return cell{}
}

// column describes a table column after the name. A flex column takes the
// width that is left.
type column struct {
	title string
	max   int
	flex  bool
}

var tabColumns = [numTabs][]column{
	tabCLIs:    {{title: "POLICY", max: 16}, {title: "INSTALLED", max: 20}, {title: "STATUS", flex: true}},
	tabKrew:    {{title: "VERSION", max: 10}, {title: "STATUS", max: 26}, {title: "DESCRIPTION", flex: true}},
	tabRepos:   {{title: "STATUS", max: 22}, {title: "URL", flex: true}},
	tabPlugins: {{title: "VERSION", max: 10}, {title: "STATUS", max: 22}, {title: "URL", flex: true}},
	tabHealth:  {{title: "STATUS", max: 18}, {title: "DETAIL", flex: true}},
}

var nameTitles = [numTabs]string{tabCLIs: "TOOL", tabKrew: "PLUGIN", tabRepos: "REPO", tabPlugins: "PLUGIN", tabHealth: "CHECK"}

// ordered puts the names in top first (sorted), then the rest (sorted). top
// is fixed for the session so toggling never moves rows under the cursor.
func ordered(names map[string]bool, top func(string) bool) []string {
	var a, b []string
	for n := range names {
		if top(n) {
			a = append(a, n)
		} else {
			b = append(b, n)
		}
	}
	slices.Sort(a)
	slices.Sort(b)
	return append(a, b...)
}

func policyLabel(p config.Policy) string {
	switch p.Kind {
	case config.Pin:
		return "pinned " + p.Pin.String()
	case config.TrackMinor:
		return fmt.Sprintf("%d.%d.x", p.Major, p.Minor)
	}
	return "latest"
}

// versionsLabel lists installed versions, the active one first, then the
// others newest first.
func versionsLabel(cs plan.CLIState) string {
	vs := slices.Clone(cs.Installed)
	version.Sort(vs) // newest first
	var out []string
	if cs.Active != nil {
		out = append(out, cs.Active.String())
	}
	for _, v := range vs {
		if cs.Active == nil || v != *cs.Active {
			out = append(out, v.String())
		}
	}
	return strings.Join(out, ", ")
}

// installedLabel is the INSTALLED cell: managed versions, then the system
// copy as "<version> (system)" alone or "+ system" after managed ones.
func installedLabel(cs plan.CLIState) string {
	label := versionsLabel(cs)
	switch {
	case cs.System == nil:
		return label
	case label != "":
		return label + " + system"
	case cs.System.Version != nil:
		return cs.System.Version.String() + " (system)"
	}
	return "(system)"
}

// rows are a tab's rows grouped by section, each section in session order.
func (m Model) rows(tab int) []row {
	var rows []row
	switch tab {
	case tabCLIs:
		rows = m.cliRows()
	case tabKrew:
		rows = m.krewRows()
	case tabRepos:
		rows = m.repoRows()
	case tabPlugins:
		rows = m.pluginRows()
	case tabHealth:
		rows = m.healthRows()
	}
	slices.SortStableFunc(rows, func(a, b row) int { return a.section - b.section })
	return rows
}

// CLI sections. A CLI is managed when it was ticked at the start of the
// session or kgear has versions of it, so ticking or unticking never
// moves a row under the cursor.
const (
	secManaged = iota
	secSystem
	secAvailable
)

// Krew sections; secUnknown has no header (the plugin state is unknown).
const (
	secInstalled = iota
	secNotInstalled
	secUnknown
)

func (m Model) cliRows() []row {
	names := map[string]bool{}
	desc := map[string]string{}
	for _, t := range m.d.Catalog.Tools() {
		names[t.Name] = true
		desc[t.Name] = t.Description
	}
	var out []row
	for _, name := range ordered(names, func(n string) bool { _, ok := m.initial.CLIs[n]; return ok }) {
		k := itemKey{kindCLI, name}
		pol, ticked := m.draft.CLIs[name]
		var cs plan.CLIState
		if m.st != nil {
			cs = m.st.CLIs[name]
		}
		policy := cell{text: "-", tone: toneFaint}
		if ticked {
			policy = cell{text: policyLabel(pol), tone: toneText}
		}
		st := m.cliStatus(k, pol, ticked, cs)
		_, initial := m.initial.CLIs[name]
		sec := secAvailable
		switch {
		case initial || len(cs.Installed) > 0 || cs.Active != nil:
			sec = secManaged
		case cs.System != nil:
			sec = secSystem
		}
		r := row{
			key: k, name: name, ticked: ticked, section: sec, desc: desc[name],
			cells: []cell{policy, {text: installedLabel(cs), tone: toneDim}, st},
		}
		// Not installed and not ticked: what the tool is says more than
		// "not installed" would, across the columns it leaves blank.
		if st.text == notInstalled && desc[name] != "" {
			r.cells = []cell{{}, {}, {mark: st.mark}}
			r.span = cell{text: desc[name], tone: toneDim}
		}
		out = append(out, r)
	}
	return out
}

func (m Model) cliStatus(k itemKey, pol config.Policy, ticked bool, cs plan.CLIState) cell {
	if m.st == nil {
		return cell{}
	}
	if m.checking(k) {
		return checkingCell
	}
	if cs.Err != nil {
		return cell{text: "error: " + oneLine(cs.Err.Error()), tone: toneErr, mark: markAlert}
	}
	installed := len(cs.Installed) > 0 || cs.Active != nil
	if !ticked {
		switch {
		case installed && m.unticked[k]:
			return cell{text: "removed on apply", tone: toneErr, mark: markRemove}
		case installed:
			return cell{text: "installed, not in config", tone: toneDim, mark: markIdle}
		case len(cs.Conflicts) > 0:
			return cell{text: "not managed: " + cs.Conflicts[0], tone: toneFaint, mark: markIdle}
		case cs.System != nil:
			return cell{text: "on PATH, not managed", tone: toneDim, mark: markIdle}
		}
		return cell{text: notInstalled, tone: toneFaint, mark: markIdle}
	}
	if len(cs.Conflicts) > 0 {
		return cell{text: "not managed: " + cs.Conflicts[0], tone: toneWarn, mark: markAlert}
	}
	target, newer, ok := pol.Resolve(cs.Available, cs.Current())
	switch {
	case !ok && len(cs.Available) == 0:
		return cell{text: "versions not checked, press r", tone: toneDim, mark: markIdle}
	case !ok:
		return cell{text: "no release matches " + policyLabel(pol), tone: toneErr, mark: markAlert}
	case !installed:
		if left, ok := m.syncWaits(pol, cs, target); ok {
			// Apply installs it now; sync would install nothing yet.
			return cell{text: "→ " + target.String() + " on apply · sync waits " + plan.DaysLeft(left),
				short: "will install " + target.String(), tone: toneText, mark: markAdd}
		}
		return cell{text: m.willInstall(target), short: "will install " + target.String(), tone: toneText, mark: markAdd}
	case cs.Active == nil:
		return cell{text: "inactive, " + target.String() + " on apply", tone: toneAccent, mark: markAdd}
	case *cs.Active == target && pol.Kind == config.Pin:
		return pinnedStatus(pol.Pin, cs)
	case *cs.Active == target && newer != nil:
		return cell{text: "major " + newer.String() + " available", tone: toneWarn, mark: markUpdate}
	case *cs.Active == target:
		return cell{text: "up to date", tone: toneOK, mark: markOK}
	case cs.Active.Less(target):
		text := target.String() + " available"
		if left, young := plan.WaitLeft(cs, target, m.draft.MinAge, m.now()); young {
			// s installs it now; only sync waits.
			return cell{text: text + " · sync waits " + plan.DaysLeft(left), short: text, tone: toneWarn, mark: markUpdate}
		}
		return cell{text: text, tone: toneWarn, mark: markUpdate}
	}
	return cell{text: "→ " + target.String() + " on apply", tone: toneAccent, mark: markAdd}
}

// syncWaits reports, for a tracked tool, that minAge holds back every
// release matching pol: sync would install nothing until target, young
// for another left, is old enough.
func (m Model) syncWaits(pol config.Policy, cs plan.CLIState, target version.V) (left time.Duration, ok bool) {
	if m.draft.MinAge <= 0 || pol.Kind == config.Pin {
		return 0, false
	}
	left, young := plan.WaitLeft(cs, target, m.draft.MinAge, m.now())
	if !young {
		return 0, false
	}
	var old []version.V
	for _, v := range cs.Available {
		if _, y := plan.WaitLeft(cs, v, m.draft.MinAge, m.now()); !y {
			old = append(old, v)
		}
	}
	if _, _, found := pol.Resolve(old, cs.Current()); found {
		return 0, false
	}
	return left, true
}

// notInstalled is the status of an unticked CLI that is nowhere on this
// machine; the row shows the tool's description instead when it has one.
const notInstalled = "not installed"

// checkingCell is the status of a row whose state is being looked up.
var checkingCell = cell{text: "checking...", tone: toneDim, mark: markChecking}

// pinnedStatus is the status of a pin that is active: whether a newer
// stable release of its major exists (u moves the pin there). A failed
// lookup is not an error; the pin needs no release list.
func pinnedStatus(pin version.V, cs plan.CLIState) cell {
	if cs.AvailableErr != nil {
		return cell{text: "pinned · versions could not be checked", tone: toneDim, mark: markOK}
	}
	if v, ok := newestStable(cs.Available, pin.Major); ok && pin.Less(v) {
		return cell{text: "pinned · " + v.String() + " available", tone: toneWarn, mark: markUpdate}
	}
	return cell{text: "pinned", tone: toneOK, mark: markOK}
}

// willInstall is the status of a ticked CLI with nothing managed yet.
func (m Model) willInstall(target version.V) string {
	if m.d.BinDir == "" {
		return "will install " + target.String()
	}
	return "will install " + target.String() + " to " + m.d.BinDir
}

// untickedStatus is the status of an unticked row: removal when it was unticked
// this session and is installed, else what it is.
func (m Model) untickedStatus(k itemKey, installed bool, notInConfig string) cell {
	switch {
	case installed && m.unticked[k]:
		return cell{text: "removed on apply", tone: toneErr, mark: markRemove}
	case installed:
		return cell{text: notInConfig, tone: toneDim, mark: markIdle}
	}
	return cell{mark: markIdle}
}

func (m Model) krewRows() []row {
	names := map[string]bool{}
	desc := map[string]string{}
	for _, e := range m.krewIdx {
		names[e.Name] = true
		desc[e.Name] = e.Description
	}
	for _, n := range m.draft.Krew.Plugins {
		names[n] = true
	}
	for _, n := range m.initial.Krew.Plugins {
		names[n] = true
	}
	for k := range m.unticked {
		if k.kind == kindKrew {
			names[k.name] = true
		}
	}
	known := m.st != nil && m.st.KrewErr == nil
	if known {
		for n := range m.st.KrewPlugins {
			names[n] = true
		}
	}
	delete(names, "krew") // krew is bootstrapped, not ticked
	var out []row
	for _, name := range ordered(names, func(n string) bool { return slices.Contains(m.initial.Krew.Plugins, n) }) {
		k := itemKey{kindKrew, name}
		ticked := slices.Contains(m.draft.Krew.Plugins, name)
		var ver string
		var installed bool
		if known {
			ver, installed = m.st.KrewPlugins[name]
		}
		var st cell
		switch {
		case !known:
		case m.checking(k):
			st = checkingCell
		case !ticked:
			st = m.untickedStatus(k, installed, "installed, not in config")
		case installed:
			st = cell{text: "installed", tone: toneOK, mark: markOK}
		default:
			st = cell{text: "not installed", tone: toneText, mark: markAdd}
		}
		sec := secUnknown
		switch {
		case known && installed:
			sec = secInstalled
		case known:
			sec = secNotInstalled
		}
		out = append(out, row{
			key: k, name: name, ticked: ticked, section: sec, desc: desc[name],
			cells: []cell{{text: ver, tone: toneDim}, st, {text: desc[name], tone: toneDim}},
		})
	}
	return out
}

func (m Model) repoRows() []row {
	names := map[string]bool{}
	for n := range m.draft.Helm.Repos {
		names[n] = true
	}
	for n := range m.initial.Helm.Repos {
		names[n] = true
	}
	for k := range m.unticked {
		if k.kind == kindRepo {
			names[k.name] = true
		}
	}
	known := m.st != nil && m.st.HelmErr == nil
	if known {
		for n := range m.st.HelmRepos {
			names[n] = true
		}
	}
	var out []row
	for _, name := range ordered(names, func(n string) bool { _, ok := m.initial.Helm.Repos[n]; return ok }) {
		k := itemKey{kindRepo, name}
		url, ticked := m.draft.Helm.Repos[name]
		if !ticked {
			url = m.repoURL(name)
		}
		var have string
		var installed bool
		if known {
			have, installed = m.st.HelmRepos[name]
		}
		var st cell
		switch {
		case !known:
		case m.checking(k):
			st = checkingCell
		case !ticked:
			st = m.untickedStatus(k, installed, "in helm, not in config")
		case installed && have == url:
			st = cell{text: "added", tone: toneOK, mark: markOK}
		case installed:
			st = cell{text: "URL changes on apply", tone: toneAccent, mark: markAdd}
		default:
			st = cell{text: "not added", tone: toneText, mark: markAdd}
		}
		out = append(out, row{
			key: k, name: name, ticked: ticked, desc: url,
			cells: []cell{st, {text: url, tone: toneDim}},
		})
	}
	return out
}

func (m Model) pluginRows() []row {
	names := map[string]bool{}
	for n := range m.draft.Helm.Plugins {
		names[n] = true
	}
	for n := range m.initial.Helm.Plugins {
		names[n] = true
	}
	for k := range m.unticked {
		if k.kind == kindPlugin {
			names[k.name] = true
		}
	}
	known := m.st != nil && m.st.HelmErr == nil
	if known {
		for n := range m.st.HelmPlugins {
			names[n] = true
		}
	}
	var out []row
	for _, name := range ordered(names, func(n string) bool { _, ok := m.initial.Helm.Plugins[n]; return ok }) {
		k := itemKey{kindPlugin, name}
		url, ticked := m.draft.Helm.Plugins[name]
		if !ticked {
			url = m.stash.plugins[name]
		}
		var ver string
		var installed bool
		if known {
			ver, installed = m.st.HelmPlugins[name]
		}
		var st cell
		switch {
		case !known:
		case m.checking(k):
			st = checkingCell
		case !ticked:
			st = m.untickedStatus(k, installed, "in helm, not in config")
		case installed:
			st = cell{text: "installed", tone: toneOK, mark: markOK}
		default:
			st = cell{text: "not installed", tone: toneText, mark: markAdd}
		}
		urlCell := cell{text: url, tone: toneDim}
		if url == "" {
			urlCell = cell{text: "URL unknown, update only", tone: toneFaint}
		}
		out = append(out, row{
			key: k, name: name, ticked: ticked, desc: url,
			cells: []cell{{text: ver, tone: toneDim}, st, urlCell},
		})
	}
	return out
}

// notes are the lines above a tab's table: section errors and hints.
func (m Model) notes(tab int, rows []row, w int) []string {
	s := m.sty
	var out []string
	add := func(style lipgloss.Style, text string) { out = append(out, noteLines(style, text, w)...) }
	st := m.st
	switch tab {
	case tabKrew:
		switch {
		case st == nil:
		case st.KrewErr != nil:
			add(s.err, "krew: "+oneLine(st.KrewErr.Error()))
		case !st.KrewPresent && len(m.stale) == 0: // stale: an apply may have installed it
			if m.draft.Krew.Enabled || len(m.draft.Krew.Plugins) > 0 {
				add(s.warn, "krew setup selected; press s to review and install, then browse plugins")
			} else {
				add(s.warn, "krew not installed; press enter to select setup, then s to review")
			}
		case m.krewIdxErr != nil:
			add(s.err, "krew index: "+oneLine(m.krewIdxErr.Error()))
		case !m.krewIdxDone:
			add(s.dim, m.spin.View()+" loading the krew index...")
		}
	case tabRepos, tabPlugins:
		_, wantHelm := m.draft.CLIs["helm"]
		cs := plan.CLIState{}
		if st != nil {
			cs = st.CLIs["helm"]
		}
		installed := cs.Active != nil || cs.System != nil
		switch {
		case st == nil:
		case st.HelmErr != nil:
			add(s.err, "helm: "+oneLine(st.HelmErr.Error()))
		case !installed && wantHelm && len(m.stale) == 0:
			add(s.warn, "helm not installed; it will be installed when you apply")
		case !installed && !wantHelm && !m.loading && len(m.stale) == 0:
			add(s.dim, "helm not installed; adding a repo or plugin also selects Helm for installation")
		}
	case tabHealth:
		out = append(out, m.healthNotes(w)...)
	}
	return out
}

// note wraps a message to the body, at most three lines, indented.
func (m Model) note(style lipgloss.Style, text string) []string {
	return noteLines(style, text, m.inner().w)
}

// noteLines wraps a message to width w, at most three lines, indented.
func noteLines(style lipgloss.Style, text string, w int) []string {
	return noteLinesN(style, text, w, 3)
}

// noteLinesN is noteLines with at most n lines.
func noteLinesN(style lipgloss.Style, text string, w, n int) []string {
	w = max(10, w-4)
	lines := strings.Split(lipgloss.Wrap(text, w, " /:"), "\n")
	if len(lines) > n {
		lines = lines[:n]
		lines[n-1] = truncate(lines[n-1]+" ...", w)
	}
	for i, l := range lines {
		lines[i] = "  " + style.Render(strings.TrimRight(l, " "))
	}
	return lines
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// truncate shortens plain text to w cells, ending in an ellipsis.
func truncate(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if lipgloss.Width(s) <= w {
		return s
	}
	var b strings.Builder
	used := 0
	for _, r := range s {
		rw := lipgloss.Width(string(r))
		if used+rw > w-1 {
			break
		}
		b.WriteRune(r)
		used += rw
	}
	return b.String() + "…"
}

// pad left-aligns plain text in w cells.
func pad(s string, w int) string {
	if n := w - lipgloss.Width(s); n > 0 {
		return s + strings.Repeat(" ", n)
	}
	return s
}

// Row geometry: the cursor bar, the status glyph, a space, the tick marker
// and a space before the name; the name column has one cell more for the
// changed mark.
const (
	gutter  = 5
	colGap  = 2
	nameMax = 24
)

// columns computes the name and column widths for a tab at width w.
func columns(tab int, rows []row, w int) (nameW int, widths []int) {
	nameW = lipgloss.Width(nameTitles[tab])
	for _, r := range rows {
		nameW = max(nameW, lipgloss.Width(r.name))
	}
	nameW = min(nameW, nameMax)
	cols := tabColumns[tab]
	widths = make([]int, len(cols))
	used := gutter + nameW + 1
	flex := -1
	for i, c := range cols {
		if c.flex {
			flex = i
			continue
		}
		cw := lipgloss.Width(c.title)
		for _, r := range rows {
			cw = max(cw, cellWidth(r.cells[i]))
		}
		widths[i] = min(cw, c.max)
		used += colGap + widths[i]
	}
	if flex >= 0 {
		widths[flex] = max(0, w-used-colGap)
	}
	// Too narrow: fixed columns give way from the right.
	for i := len(widths) - 1; i >= 0 && used > w; i-- {
		if i == flex {
			continue
		}
		cut := min(widths[i], used-w)
		widths[i] -= cut
		used -= cut
		if widths[i] < 3 {
			used -= colGap + widths[i]
			widths[i] = 0
		}
	}
	return nameW, widths
}

func cellWidth(c cell) int {
	return lipgloss.Width(c.text)
}

// titlesLine is the faint column title line.
func (m Model) titlesLine(tab int, nameW int, widths []int) string {
	var b strings.Builder
	b.WriteString(strings.Repeat(" ", gutter))
	b.WriteString(pad(nameTitles[tab], nameW+1))
	for i, c := range tabColumns[tab] {
		if widths[i] == 0 {
			continue
		}
		b.WriteString(strings.Repeat(" ", colGap))
		b.WriteString(pad(truncate(c.title, widths[i]), widths[i]))
	}
	return m.sty.faint.Render(strings.TrimRight(b.String(), " "))
}

// sectionLine is a group header w cells wide: its title, how many rows it
// holds, and a rule to the edge.
func (m Model) sectionLine(tab, sec, n, w int) string {
	return m.ruleTitle(1, m.sty.section.Render(sectionTitle(tab, sec))+" "+m.sty.faint.Render(fmt.Sprint(n)), w)
}

// ruleTitle is a styled title indent cells in, then a rule to w cells.
func (m Model) ruleTitle(indent int, title string, w int) string {
	head := strings.Repeat(" ", indent) + title + " "
	return head + m.sty.rule.Render(strings.Repeat("─", max(0, w-lipgloss.Width(head))))
}

// painter builds one line from styled pieces, laying the selection
// background under each piece when the line is selected.
type painter struct {
	b   strings.Builder
	sel bool
	sty styles
	w   int
}

func (p *painter) add(st lipgloss.Style, text string) {
	if text == "" {
		return
	}
	if !p.sel && strings.TrimSpace(text) == "" {
		p.b.WriteString(text)
		p.w += len(text)
		return
	}
	if p.sel {
		st = p.sty.onSel(st)
	}
	p.b.WriteString(st.Render(text))
	p.w += lipgloss.Width(text)
}

// bar adds the cursor bar of a selected line; where the selection is
// reversed it stays as drawn, a half block beside the reversed row.
func (p *painter) bar(st lipgloss.Style) {
	if p.sty.th.reverseSel {
		p.b.WriteString(st.Render("▌"))
		p.w++
		return
	}
	p.add(st, "▌")
}

// line pads to w (in the background when selected) and returns the line.
func (p *painter) line(w int) string {
	if n := w - p.w; n > 0 {
		p.add(lipgloss.NewStyle(), strings.Repeat(" ", n))
	}
	return p.b.String()
}

// removing reports whether k is unticked this session and will be removed
// on apply.
func (m Model) removing(k itemKey) bool {
	return m.unticked[k] && !m.inDraft(k) && m.installedOrUnknown(k)
}

// changed reports whether k differs from what is saved (on a first run,
// from what was found): the row has unsaved changes.
func (m Model) changed(k itemKey) bool {
	base := m.saved
	if m.d.FirstRun {
		base = m.initial
	}
	d := m.draft
	switch k.kind {
	case kindCheck, kindCron:
		return false
	case kindCLI:
		a, ok1 := base.CLIs[k.name]
		b, ok2 := d.CLIs[k.name]
		return ok1 != ok2 || a != b
	case kindKrew:
		return slices.Contains(base.Krew.Plugins, k.name) != slices.Contains(d.Krew.Plugins, k.name)
	case kindRepo:
		a, ok1 := base.Helm.Repos[k.name]
		b, ok2 := d.Helm.Repos[k.name]
		return ok1 != ok2 || a != b
	}
	a, ok1 := base.Helm.Plugins[k.name]
	b, ok2 := d.Helm.Plugins[k.name]
	return ok1 != ok2 || a != b
}

// renderRow draws one table line w cells wide; cells are truncated to
// their columns.
func (m Model) renderRow(r row, selected bool, nameW int, widths []int, w int) string {
	s := m.sty
	p := &painter{sel: selected, sty: s}
	if selected {
		p.bar(s.cursorBar)
	} else {
		p.add(s.text, " ")
	}
	if g := r.statusGlyph(); g.text != "" {
		st := s.tone(g.tone)
		if g.tone != toneFaint && g.tone != toneDim {
			st = st.Bold(true)
		}
		p.add(st, g.text)
	} else {
		p.add(s.text, " ")
	}
	p.add(s.text, " ")
	switch {
	case r.key.kind == kindCheck || r.key.kind == kindCron:
		p.add(s.text, " ") // checks are not ticked
	case m.removing(r.key):
		p.add(s.err.Bold(true), "✗")
	case r.ticked:
		p.add(s.accentBold, "●")
	default:
		p.add(s.faint, "○")
	}
	p.add(s.text, " ")
	name := truncate(r.name, nameW)
	switch {
	case selected:
		p.add(s.bold, name)
	case r.ticked:
		p.add(s.text, name)
	default:
		p.add(s.dim, name)
	}
	used := lipgloss.Width(name)
	if m.changed(r.key) {
		p.add(s.accentBold, "*")
		used++
	}
	p.add(s.text, strings.Repeat(" ", max(0, nameW+1-used)))
	if r.span.text != "" {
		p.add(s.text, strings.Repeat(" ", colGap))
		p.add(s.tone(r.span.tone), truncate(r.span.text, max(0, w-p.w)))
		if !selected {
			return p.b.String()
		}
		return p.line(w)
	}
	for i, c := range r.cells {
		cw := widths[i]
		if cw == 0 {
			continue
		}
		p.add(s.text, strings.Repeat(" ", colGap))
		full := c.text
		if c.short != "" && cellWidth(c) > cw && lipgloss.Width(c.short) <= cw {
			full = c.short
		}
		text := truncate(full, cw)
		p.add(s.tone(c.tone), text)
		if i < len(r.cells)-1 {
			p.add(s.text, strings.Repeat(" ", max(0, cw-lipgloss.Width(text))))
		}
	}
	if !selected {
		return p.b.String()
	}
	return p.line(w)
}
