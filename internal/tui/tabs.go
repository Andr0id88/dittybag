package tui

import (
	"fmt"
	"slices"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/Andr0id88/dittybag/internal/config"
	"github.com/Andr0id88/dittybag/internal/plan"
	"github.com/Andr0id88/dittybag/internal/version"
)

// The tabs, in order.
const (
	tabCLIs = iota
	tabKrew
	tabRepos
	tabPlugins
	numTabs
)

var tabNames = [numTabs]string{"CLIs", "Krew plugins", "Helm repos", "Helm plugins"}

// kind is what a row manages; it matches the tab it lives on.
type kind int

const (
	kindCLI kind = iota
	kindKrew
	kindRepo
	kindPlugin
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

// cell is one column of a row. suffix is drawn dim after text. short, if
// set, replaces text when text and suffix do not both fit but short does.
type cell struct {
	text   string
	tone   tone
	suffix string
	short  string
}

// row is one line of a tab.
type row struct {
	key    itemKey
	name   string
	ticked bool
	desc   string // shown on the status line when the cursor is on the row
	cells  []cell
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
}

var nameTitles = [numTabs]string{"TOOL", "PLUGIN", "REPO", "PLUGIN"}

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

func (m Model) rows(tab int) []row {
	switch tab {
	case tabCLIs:
		return m.cliRows()
	case tabKrew:
		return m.krewRows()
	case tabRepos:
		return m.repoRows()
	}
	return m.pluginRows()
}

func (m Model) adoptedSuffix(k itemKey) string {
	if m.adopted[k] {
		return "adopted"
	}
	return ""
}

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
		st.suffix = m.adoptedSuffix(k)
		out = append(out, row{
			key: k, name: name, ticked: ticked, desc: desc[name],
			cells: []cell{policy, {text: installedLabel(cs), tone: toneDim}, st},
		})
	}
	return out
}

func (m Model) cliStatus(k itemKey, pol config.Policy, ticked bool, cs plan.CLIState) cell {
	if m.st == nil {
		return cell{}
	}
	if cs.Err != nil {
		return cell{text: "error: " + oneLine(cs.Err.Error()), tone: toneErr}
	}
	installed := len(cs.Installed) > 0 || cs.Active != nil
	if !ticked {
		switch {
		case installed && m.unticked[k]:
			return cell{text: "removed on apply", tone: toneErr}
		case installed:
			return cell{text: "installed, not in config", tone: toneDim}
		case len(cs.Conflicts) > 0:
			return cell{text: "not managed: " + cs.Conflicts[0], tone: toneFaint}
		case cs.System != nil:
			return cell{text: "on PATH, not managed", tone: toneDim}
		}
		return cell{text: "not installed", tone: toneFaint}
	}
	if m.loading && pol.Kind != config.Pin && len(cs.Available) == 0 {
		return cell{text: "checking...", tone: toneDim}
	}
	if len(cs.Conflicts) > 0 {
		return cell{text: "not managed: " + cs.Conflicts[0], tone: toneWarn}
	}
	target, newer, ok := pol.Resolve(cs.Available, cs.Current())
	switch {
	case !ok && len(cs.Available) == 0:
		return cell{text: "versions not checked, press r", tone: toneDim}
	case !ok:
		return cell{text: "no release matches " + policyLabel(pol), tone: toneErr}
	case !installed:
		return cell{text: m.willInstall(target), short: "will install " + target.String(), tone: toneText}
	case cs.Active == nil:
		return cell{text: "inactive, " + target.String() + " on apply", tone: toneAccent}
	case *cs.Active == target && newer != nil:
		return cell{text: "major " + newer.String() + " available", tone: toneWarn}
	case *cs.Active == target:
		return cell{text: "✓ up to date", tone: toneOK}
	case cs.Active.Less(target):
		return cell{text: "↑ " + target.String() + " available", tone: toneAccent}
	}
	return cell{text: "→ " + target.String() + " on apply", tone: toneAccent}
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
		return cell{text: "removed on apply", tone: toneErr}
	case installed:
		return cell{text: notInConfig, tone: toneDim}
	}
	return cell{}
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
		case !ticked:
			st = m.untickedStatus(k, installed, "installed, not in config")
		case installed:
			st = cell{text: "✓ installed", tone: toneOK}
		default:
			st = cell{text: "not installed", tone: toneText}
		}
		st.suffix = m.adoptedSuffix(k)
		out = append(out, row{
			key: k, name: name, ticked: ticked, desc: desc[name],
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
		case !ticked:
			st = m.untickedStatus(k, installed, "in helm, not in config")
		case installed && have == url:
			st = cell{text: "✓ added", tone: toneOK}
		case installed:
			st = cell{text: "URL changes on apply", tone: toneAccent}
		default:
			st = cell{text: "not added", tone: toneText}
		}
		st.suffix = m.adoptedSuffix(k)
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
		case !ticked:
			st = m.untickedStatus(k, installed, "in helm, not in config")
		case installed:
			st = cell{text: "✓ installed", tone: toneOK}
		default:
			st = cell{text: "not installed", tone: toneText}
		}
		st.suffix = m.adoptedSuffix(k)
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
func (m Model) notes(tab int, rows []row) []string {
	s := m.sty
	var out []string
	add := func(style lipgloss.Style, text string) { out = append(out, m.note(style, text)...) }
	st := m.st
	switch tab {
	case tabKrew:
		switch {
		case st == nil:
		case st.KrewErr != nil:
			add(s.err, "krew: "+oneLine(st.KrewErr.Error()))
		case !st.KrewPresent:
			add(s.warn, "krew not installed; it will be installed when you apply")
		case m.krewIdxErr != nil:
			add(s.err, "krew index: "+oneLine(m.krewIdxErr.Error()))
		case !m.krewIdxDone:
			add(s.dim, m.spin.View()+" loading the krew index...")
		}
		if len(rows) == 0 && len(out) == 0 && st != nil {
			add(s.dim, "no krew plugins")
		}
	case tabRepos, tabPlugins:
		what := map[int]string{tabRepos: "repos", tabPlugins: "plugins"}[tab]
		_, wantHelm := m.draft.CLIs["helm"]
		switch {
		case st == nil:
		case st.HelmErr != nil:
			add(s.err, "helm: "+oneLine(st.HelmErr.Error()))
		case !st.HaveHelm && wantHelm:
			add(s.warn, "helm not installed; it will be installed when you apply")
		}
		if len(rows) == 0 && (st == nil || st.HelmErr == nil) {
			add(s.dim, "no helm "+what+" yet; press a to add one")
		}
	}
	return out
}

// note wraps a message to the screen, at most three lines, indented.
func (m Model) note(style lipgloss.Style, text string) []string {
	w := max(10, m.width-4)
	lines := strings.Split(lipgloss.Wrap(text, w, " /:"), "\n")
	if len(lines) > 3 {
		lines = lines[:3]
		lines[2] = truncate(lines[2]+" ...", w)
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

const (
	gutter  = 2 // cursor bar and space
	boxW    = 4 // "[x] "
	colGap  = 2
	nameMax = 24
)

// layout computes the name and column widths for a tab at width w.
func layout(tab int, rows []row, w int) (nameW int, widths []int) {
	nameW = lipgloss.Width(nameTitles[tab])
	for _, r := range rows {
		nameW = max(nameW, lipgloss.Width(r.name))
	}
	nameW = min(nameW, nameMax)
	cols := tabColumns[tab]
	widths = make([]int, len(cols))
	used := gutter + boxW + nameW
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
	return nameW, widths
}

func cellWidth(c cell) int {
	n := lipgloss.Width(c.text)
	if c.suffix != "" {
		n += 2 + lipgloss.Width(c.suffix)
	}
	return n
}

// renderHeader is the dim column title line.
func (m Model) renderHeader(tab int, nameW int, widths []int) string {
	var b strings.Builder
	b.WriteString(strings.Repeat(" ", gutter+boxW))
	b.WriteString(pad(nameTitles[tab], nameW))
	for i, c := range tabColumns[tab] {
		if widths[i] == 0 {
			continue
		}
		b.WriteString(strings.Repeat(" ", colGap))
		b.WriteString(pad(truncate(c.title, widths[i]), widths[i]))
	}
	return m.sty.faint.Render(strings.TrimRight(b.String(), " "))
}

// renderRow draws one table line; cells are truncated to their columns.
func (m Model) renderRow(r row, selected bool, nameW int, widths []int) string {
	s := m.sty
	var b strings.Builder
	if selected {
		b.WriteString(s.cursorBar.Render("▌") + " ")
	} else {
		b.WriteString("  ")
	}
	if r.ticked {
		b.WriteString(s.dim.Render("[") + s.accentBold.Render("x") + s.dim.Render("]") + " ")
	} else {
		b.WriteString(s.faint.Render("[ ]") + " ")
	}
	name := pad(truncate(r.name, nameW), nameW)
	switch {
	case selected:
		b.WriteString(s.bold.Render(name))
	case r.ticked:
		b.WriteString(s.text.Render(name))
	default:
		b.WriteString(s.dim.Render(name))
	}
	for i, c := range r.cells {
		w := widths[i]
		if w == 0 {
			continue
		}
		b.WriteString(strings.Repeat(" ", colGap))
		full := c.text
		if c.short != "" && c.suffix != "" && cellWidth(c) > w &&
			lipgloss.Width(c.short)+2+lipgloss.Width(c.suffix) <= w {
			full = c.short
		}
		text := truncate(full, w)
		out := s.tone(c.tone).Render(text)
		used := lipgloss.Width(text)
		if c.suffix != "" && used+2+lipgloss.Width(c.suffix) <= w {
			sep := "  "
			if text == "" {
				sep = ""
			}
			out += sep + s.dim.Italic(true).Render(c.suffix)
			used += len(sep) + lipgloss.Width(c.suffix)
		}
		b.WriteString(out)
		if i < len(r.cells)-1 {
			b.WriteString(strings.Repeat(" ", max(0, w-used)))
		}
	}
	return b.String()
}
