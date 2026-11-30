package tui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/Andr0id88/dittybag/internal/plan"
)

// lastSyncText is the footer's "last sync" part.
func (m Model) lastSyncText() (string, tone) {
	switch {
	case m.lastSyncErr != nil:
		return "last sync unreadable", toneWarn
	case m.lastSync == nil:
		return "last sync never", toneDim
	}
	s := "last sync " + ago(m.now().Sub(m.lastSync.At))
	if m.lastSync.Failures > 0 {
		return fmt.Sprintf("%s, %d failed", s, m.lastSync.Failures), toneWarn
	}
	return s, toneDim
}

func ago(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	}
	return fmt.Sprintf("%dd ago", int(d.Hours()/24))
}

// applyCounts is what apply would do now, counted from the planner's
// actions: CLIs to install (nothing managed yet) or update (a managed version
// exists), CLIs removed (once per tool), and krew plugins, helm repos and
// helm plugins installed or removed, and the plan's errors (the confirm
// screen opens for those too). ok is false until the state is known.
func (m Model) applyCounts() (install, update, remove, errs int, ok bool) {
	if m.st == nil {
		return 0, 0, 0, 0, false
	}
	p := plan.Build(m.draft, *m.st, plan.Apply, m.Removals())
	changed, removed := map[string]bool{}, map[string]bool{}
	for _, a := range p.Actions {
		switch a.Kind {
		case plan.InstallCLI, plan.SwitchCLI:
			if changed[a.Name] {
				continue
			}
			changed[a.Name] = true
			if cs := m.st.CLIs[a.Name]; len(cs.Installed) > 0 || cs.Active != nil {
				update++
			} else {
				install++
			}
		case plan.RemoveCLI:
			if !removed[a.Name] {
				removed[a.Name] = true
				remove++
			}
		case plan.KrewInstall, plan.HelmPluginInstall:
			install++
		case plan.HelmRepoAdd:
			if _, have := m.st.HelmRepos[a.Name]; have {
				update++ // URL changed
			} else {
				install++
			}
		case plan.KrewUninstall, plan.HelmRepoRemove, plan.HelmPluginUninstall:
			remove++
		}
	}
	return install, update, remove, len(p.Errors), true
}

func (m Model) tabCount(tab int) int {
	switch tab {
	case tabCLIs:
		return len(m.draft.CLIs)
	case tabKrew:
		return len(m.draft.Krew.Plugins)
	case tabRepos:
		return len(m.draft.Helm.Repos)
	}
	return len(m.draft.Helm.Plugins)
}

// adoptedSummary counts adopted items by kind: "2 CLIs, 1 krew plugin and
// 3 helm repos". Kinds with none are left out; "" when nothing was adopted.
func adoptedSummary(adopted []string) string {
	kinds := []struct{ prefix, one, many string }{
		{"cli:", "CLI", "CLIs"},
		{"krew:", "krew plugin", "krew plugins"},
		{"helm-repo:", "helm repo", "helm repos"},
		{"helm-plugin:", "helm plugin", "helm plugins"},
	}
	var parts []string
	for _, k := range kinds {
		n := 0
		for _, a := range adopted {
			if strings.HasPrefix(a, k.prefix) {
				n++
			}
		}
		if n > 0 {
			parts = append(parts, count(n, k.one, k.many))
		}
	}
	return joinAnd(parts)
}

// count is "1 thing" or "n things".
func count(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// joinAnd joins "a, b and c".
func joinAnd(parts []string) string {
	if len(parts) <= 1 {
		return strings.Join(parts, "")
	}
	return strings.Join(parts[:len(parts)-1], ", ") + " and " + parts[len(parts)-1]
}

// bannerLines is the first-run note above the table, wrapped to w and
// at most two lines.
func (m Model) bannerLines(w int) []string {
	if !m.d.FirstRun {
		return nil
	}
	text := "First run: nothing found on this machine, so a starter set is ticked. Review and press s to apply."
	if found := adoptedSummary(m.d.Adopted); found != "" {
		text = "First run: found " + found + " on this machine. Nothing changes until you press s."
	}
	lines := wrapLines(m.sty.banner, text, max(10, w-2), 2)
	for i, l := range lines {
		lines[i] = " " + l
	}
	return lines
}

// bodyHeight is the number of lines inside the frame.
func (m Model) bodyHeight() int {
	_, body := m.frame()
	return body.h
}

// listHeight is the number of table lines (rows and section headers) that
// fit.
func (m Model) listHeight() int { return m.layout().rows.h }

// View renders the screen.
func (m Model) View() tea.View {
	l := m.layout()
	lines := make([]string, 0, l.height)
	lines = append(lines, m.headerLine())
	if l.framed {
		lines = append(lines, m.topBorder(l))
	} else {
		lines = append(lines, m.tabsLine(), m.tabRule())
	}
	lines = append(lines, m.bodyLines(l)...)
	lines = append(lines, m.bottomRule(l), m.messageLine(), m.keyBar())
	for i, ln := range lines {
		if lipgloss.Width(ln) > l.width {
			lines[i] = ansi.Truncate(ln, l.width, "")
		}
	}
	if len(lines) > l.height {
		lines = lines[:l.height]
	}
	v := tea.NewView(strings.Join(lines, "\n"))
	v.AltScreen = true
	v.WindowTitle = "dittybag"
	return v
}

// sep joins styled parts with a faint middle dot.
func (m Model) sep(parts []string) string {
	return strings.Join(parts, m.sty.faint.Render(" · "))
}

// summaryPart is one piece of the header summary; the lowest drop goes
// first when the line is too narrow.
type summaryPart struct {
	text string
	st   lipgloss.Style
	drop int
}

// summary is the header's right side: what is managed, what apply would
// do, the last sync and cron.
func (m Model) summary() []summaryPart {
	s := m.sty
	d := m.draft
	managed := len(d.CLIs) + len(d.Krew.Plugins) + len(d.Helm.Repos) + len(d.Helm.Plugins)
	parts := []summaryPart{{fmt.Sprintf("%d managed", managed), s.dim, 2}}
	inst, upd, rm, errs, known := m.applyCounts()
	if known && inst+upd+rm+errs == 0 {
		parts = append(parts, summaryPart{"nothing to apply", s.dim, 3})
	}
	for _, c := range []struct {
		n    int
		text string
		st   lipgloss.Style
	}{
		{upd, count(upd, "update", "updates"), s.accent},
		{inst, fmt.Sprintf("%d to install", inst), s.accent},
		{rm, fmt.Sprintf("%d to remove", rm), s.err},
		{errs, count(errs, "error", "errors"), s.err},
	} {
		if c.n > 0 {
			parts = append(parts, summaryPart{c.text, c.st, 9})
		}
	}
	last, lt := m.lastSyncText()
	parts = append(parts, summaryPart{last, s.tone(lt), 4})
	switch m.cron {
	case cronOn:
		parts = append(parts, summaryPart{"cron on", s.dim, 1})
	case cronOff:
		parts = append(parts, summaryPart{"cron off", s.dim, 1})
	case cronLoading, cronUnknown:
		parts = append(parts, summaryPart{"cron unknown", s.dim, 1})
	}
	return parts
}

// headerLine is the name and version, and the summary on the right. Parts
// of the summary give way, least important first, when space runs out.
func (m Model) headerLine() string {
	s := m.sty
	w := max(1, m.width)
	parts := m.summary()
	render := func(ps []summaryPart) string {
		var out []string
		for _, p := range ps {
			out = append(out, p.st.Render(p.text))
		}
		return m.sep(out) + " "
	}
	for _, withVer := range []bool{true, false} {
		left := " " + s.brand.Render("dittybag")
		if withVer && m.d.Version != "" {
			left += " " + s.dim.Render(m.d.Version)
		}
		ps := slices.Clone(parts)
		for len(ps) > 0 {
			right := render(ps)
			if gap := w - lipgloss.Width(left) - lipgloss.Width(right); gap >= 2 {
				return left + strings.Repeat(" ", gap) + right
			}
			low := 0
			for i, p := range ps {
				if p.drop < ps[low].drop {
					low = i
				}
			}
			ps = slices.Delete(ps, low, low+1)
		}
		if !withVer || m.d.Version == "" {
			return left
		}
	}
	return " " + s.brand.Render("dittybag")
}

// tabLabel is a tab's name and count, styled for active or idle.
func (m Model) tabLabel(i int, name string) string {
	s := m.sty
	n := fmt.Sprint(m.tabCount(i))
	if i == m.tab {
		return " " + s.tabActive.Render(name) + " " + s.accent.Render(n) + " "
	}
	return " " + s.tabIdle.Render(name) + " " + s.faint.Render(n) + " "
}

// tabNamesFor returns the tab names that fit in w cells with gap cells
// between labels: the full names, else the short ones.
func (m Model) tabNamesFor(w, gap int) [numTabs]string {
	total := 0
	for i, n := range tabNames {
		total += lipgloss.Width(n) + len(fmt.Sprint(m.tabCount(i))) + 3 + gap
	}
	if total <= w {
		return tabNames
	}
	return tabShort
}

// junction is the rule with a tee where the details separator meets it.
func (m Model) junction(n, x0, sepX int, tee string) string {
	if sepX < x0 || sepX >= x0+n {
		return m.sty.rule.Render(strings.Repeat("─", max(0, n)))
	}
	return m.sty.rule.Render(strings.Repeat("─", sepX-x0) + tee + strings.Repeat("─", n-(sepX-x0)-1))
}

// sepX is the column of the separator between the table and the details
// pane, or -1.
func (l layout) sepX() int {
	if l.details.w == 0 {
		return -1
	}
	return l.details.x - 1
}

// topBorder is the panel's top edge with the tabs drawn into it.
func (m Model) topBorder(l layout) string {
	s := m.sty
	w := l.width
	names := m.tabNamesFor(w-4, 2)
	var b strings.Builder
	b.WriteString(s.rule.Render("╭"))
	x := 1
	for i, name := range names {
		label := m.tabLabel(i, name)
		lw := lipgloss.Width(label)
		if i > 0 {
			if x+2+lw > w-2 {
				break
			}
			b.WriteString(s.rule.Render("──"))
			x += 2
		}
		if x+lw > w-2 {
			break
		}
		b.WriteString(label)
		x += lw
	}
	b.WriteString(m.junction(w-1-x, x, l.sepX(), "┬"))
	b.WriteString(s.rule.Render("╮"))
	return b.String()
}

// tabsLine is the unframed tab bar.
func (m Model) tabsLine() string {
	var b strings.Builder
	b.WriteString(" ")
	for i, name := range m.tabNamesFor(m.width-2, 1) {
		b.WriteString(m.tabLabel(i, name) + " ")
	}
	return b.String()
}

// tabRule is the unframed rule under the tabs, accented under the active
// one.
func (m Model) tabRule() string {
	s := m.sty
	w := max(1, m.width)
	x := 1
	names := m.tabNamesFor(m.width-2, 1)
	for i := 0; i < m.tab; i++ {
		x += lipgloss.Width(m.tabLabel(i, names[i])) + 1
	}
	aw := lipgloss.Width(m.tabLabel(m.tab, names[m.tab]))
	if x >= w {
		return s.rule.Render(strings.Repeat("─", w))
	}
	aw = min(aw, w-x)
	return s.rule.Render(strings.Repeat("─", x)) + s.ruleActive.Render(strings.Repeat("━", aw)) +
		s.rule.Render(strings.Repeat("─", max(0, w-x-aw)))
}

// listInfo is the filter and position note on the bottom rule.
func (m Model) listInfo(l layout) string {
	if !m.listMode() {
		return ""
	}
	rows := m.visibleRows()
	var info []string
	if q := m.filter[m.tab]; q != "" {
		info = append(info, fmt.Sprintf("filter %q: %d", q, len(rows)))
	}
	ents := entries(m.tab, rows)
	if len(ents) > l.rows.h {
		from, to := window(ents, m.offset[m.tab], l.rows.h)
		first, last := -1, -1
		for _, e := range ents[from:to] {
			if e.row < 0 {
				continue
			}
			if first < 0 {
				first = e.row
			}
			last = e.row
		}
		if first >= 0 {
			info = append(info, fmt.Sprintf("%d-%d of %d", first+1, last+1, len(rows)))
		}
	}
	return strings.Join(info, " · ")
}

// bottomRule closes the panel (or the body when unframed), with the list
// position on the right.
func (m Model) bottomRule(l layout) string {
	s := m.sty
	w := l.width
	info := m.listInfo(l)
	left, right, corner := "", "", 0
	if l.framed {
		left, right, corner = "╰", "╯", 1
	}
	n := w - 2*corner // dashes and info between the corners
	if info == "" || lipgloss.Width(info)+6 > n {
		return s.rule.Render(left) + m.junction(n, corner, l.sepX(), "┴") + s.rule.Render(right)
	}
	iw := lipgloss.Width(info) + 2
	fill := n - iw - 2
	return s.rule.Render(left) + m.junction(fill, corner, l.sepX(), "┴") + " " + s.dim.Render(info) + " " +
		s.rule.Render("──"+right)
}

// bodyLines draws everything between the top and bottom rules.
func (m Model) bodyLines(l layout) []string {
	var left []string
	switch m.mode {
	case modeHelp:
		left = m.helpLines(l.list.w)
	case modePicker:
		if l.details.w == 0 {
			left = m.pickerLines(l.list.w, l.list.h)
		} else {
			left = m.listLines(l)
		}
	case modeConfirm:
		left = m.page(m.confirmLines())
	case modeApplying:
		left = m.applyingLines()
	case modeResult:
		left = m.page(m.resultLines())
	default:
		left = m.listLines(l)
	}
	if len(left) > l.list.h {
		left = left[:l.list.h]
	}
	for len(left) < l.list.h {
		left = append(left, "")
	}
	for i := range left {
		left[i] = fit(left[i], l.list.w)
	}
	if o := l.overlay; o.w > 0 {
		var box []string
		switch m.mode {
		case modeDetails:
			box = m.boxLines("details", m.detailsLines(o.w-4), o.w, o.h)
		case modeAdd:
			box = m.boxLines(m.addTitle(), m.addLines(), o.w, o.h)
		}
		for i, bl := range box {
			if y := o.y - l.list.y + i; y >= 0 && y < len(left) {
				left[y] = splice(left[y], bl, o.x-l.list.x)
			}
		}
	}
	var right []string
	if l.details.w > 0 {
		if m.mode == modePicker {
			right = paneLines(m.pickerLines(l.details.w-2, l.details.h), l.details.w, l.details.h)
		} else {
			right = paneLines(m.detailsLines(l.details.w-2), l.details.w, l.details.h)
		}
	}
	bar := m.sty.rule.Render("│")
	out := make([]string, len(left))
	for i, ln := range left {
		if right != nil {
			ln += bar + right[i]
		}
		if l.framed {
			ln = bar + ln + bar
		}
		out[i] = ln
	}
	return out
}

// listLines is the table: banner, notes, column titles, then the visible
// window of section headers and rows.
func (m Model) listLines(l layout) []string {
	out := append(slices.Clone(l.banner), l.notes...)
	rows := m.visibleRows()
	if len(rows) == 0 {
		if q := m.filter[m.tab]; q != "" {
			out = append(out, m.sty.dim.Render(fmt.Sprintf("  nothing matches %q; esc clears the filter", q)))
		}
		return out
	}
	out = append(out, m.titlesLine(m.tab, l.nameW, l.colW))
	ents := entries(m.tab, rows)
	counts := map[int]int{}
	for _, r := range rows {
		counts[r.section]++
	}
	from, to := window(ents, m.offset[m.tab], l.rows.h)
	for _, e := range ents[from:to] {
		if e.row < 0 {
			out = append(out, m.sectionLine(m.tab, e.section, counts[e.section]))
			continue
		}
		out = append(out, m.renderRow(rows[e.row], e.row == m.cursor[m.tab], l.nameW, l.colW, l.list.w))
	}
	return out
}

// messageLine is the line under the panel: a question, the filter input,
// a status message, or the row's description when no pane shows it.
func (m Model) messageLine() string {
	s := m.sty
	w := max(1, m.width)
	if l := m.flowStatus(); l != "" {
		return l
	}
	switch {
	case m.mode == modeQuit:
		return " " + s.warn.Bold(true).Render("Discard changes? [y/N]")
	case m.mode == modeFilter:
		return " " + m.input.View()
	case m.status != "":
		return " " + s.tone(m.tone).Render(truncate(m.status, w-2))
	case m.loading:
		return " " + m.spin.View() + " " + s.dim.Render("checking versions...")
	}
	if r, ok := m.currentRow(); ok && r.desc != "" && m.mode == modeBrowse && !m.wide() {
		return " " + s.dim.Render(truncate(r.desc, w-2))
	}
	return ""
}

// keyItem is one entry of the key bar.
type keyItem struct {
	key, label string
	hot        bool // drawn in the accent: the thing to do next
}

// keyItems are the keys that work now, most useful first. The help key is
// added by the bar itself.
func (m Model) keyItems() []keyItem {
	switch m.mode {
	case modeHelp:
		return []keyItem{{"", "press any key to close", false}}
	case modeQuit:
		return []keyItem{{"y", "discard and quit", false}, {"any key", "back", false}}
	case modeFilter:
		return []keyItem{{"enter", "keep filter", false}, {"esc", "clear", false}}
	case modeDetails:
		return []keyItem{{"j/k", "move", false}, {"esc", "close", false}}
	case modeAdd:
		return []keyItem{{"enter", "add", false}, {"tab", "next field", false}, {"esc", "cancel", false}}
	case modePicker:
		out := []keyItem{{"enter", "pin", false}, {"j/k", "move", false}}
		if n := m.pick.hiddenPre(); n > 0 && !m.pick.showPre {
			out = append(out, keyItem{"ctrl+p", "show " + plural(n, "prerelease", "prereleases"), false})
		} else if n > 0 {
			out = append(out, keyItem{"ctrl+p", "hide prereleases", false})
		}
		return append(out, keyItem{"esc", "cancel", false})
	case modeConfirm:
		verb := "apply"
		if len(m.run.plan.Actions) == 0 {
			verb = "save"
		}
		return []keyItem{{"y", verb, true}, {"n", "back", false}, {"j/k", "scroll", false}}
	case modeApplying:
		if m.run.cancelled {
			return []keyItem{{"ctrl+c", "quit now", false}}
		}
		return []keyItem{{"ctrl+c", "cancel", false}}
	case modeResult:
		if m.run.saveErr != nil {
			return []keyItem{{"enter", "back", false}}
		}
		return []keyItem{{"enter", "continue", true}, {"q", "quit", false}, {"j/k", "scroll", false}}
	}
	var out []keyItem
	r, ok := m.currentRow()
	if ok {
		if r.ticked {
			out = append(out, keyItem{"space", "untick", false})
		} else {
			out = append(out, keyItem{"space", "tick", false})
		}
	}
	switch m.tab {
	case tabCLIs:
		if ok {
			out = append(out, keyItem{"enter", "pin", false})
			if r.ticked {
				out = append(out, keyItem{"p", "policy", false})
			}
		}
	case tabRepos, tabPlugins:
		out = append(out, keyItem{"a", "add", false})
	}
	inst, upd, rm, errs, known := m.applyCounts()
	switch {
	case m.dirty():
		out = append(out, keyItem{"s", "apply", true})
	case !known || inst+upd+rm+errs > 0:
		out = append(out, keyItem{"s", "apply", false})
	}
	out = append(out, keyItem{"/", "filter", false})
	if m.filter[m.tab] != "" {
		out = append(out, keyItem{"esc", "clear filter", false})
	}
	if ok && !m.wide() {
		out = append(out, keyItem{"i", "details", false})
	}
	out = append(out, keyItem{"r", "recheck", false}, keyItem{"tab", "next tab", false}, keyItem{"q", "quit", false})
	return out
}

// keyBar draws the key items that fit, always ending in "? help" where
// help is available.
func (m Model) keyBar() string {
	s := m.sty
	w := max(1, m.width)
	items := m.keyItems()
	render := func(it keyItem) string {
		switch {
		case it.key == "":
			return s.dim.Render(it.label)
		case it.hot:
			return s.accentBold.Render(it.key + " " + it.label)
		}
		return s.key.Render(it.key) + " " + s.dim.Render(it.label)
	}
	var tail []string
	if m.mode == modeBrowse {
		tail = []string{render(keyItem{"?", "help", false})}
	}
	for n := len(items); n >= 0; n-- {
		var parts []string
		for _, it := range items[:n] {
			parts = append(parts, render(it))
		}
		line := " " + m.sep(append(parts, tail...))
		if lipgloss.Width(line) <= w {
			return line
		}
	}
	return ""
}

// helpGroup is a titled set of keys on the help screen.
type helpGroup struct {
	title string
	keys  [][2]string
}

var helpGroups = []helpGroup{
	{"Move", [][2]string{
		{"j k  ↑ ↓", "move"},
		{"g G", "first, last row"},
		{"pgup pgdn", "page (ctrl+u, ctrl+d)"},
		{"tab 1-4", "switch tab (h, l)"},
	}},
	{"Select", [][2]string{
		{"space", "tick or untick (x)"},
		{"enter", "pick an exact version"},
		{"p", "cycle pin, minor, latest"},
		{"a", "add a helm repo or plugin"},
	}},
	{"View", [][2]string{
		{"/", "filter; esc clears"},
		{"i", "details of the row"},
		{"r", "check versions again"},
	}},
	{"Apply", [][2]string{
		{"s", "review and apply"},
		{"q", "quit"},
		{"?", "this help"},
	}},
}

// helpLines lays the key groups out in two columns where they fit.
func (m Model) helpLines(w int) []string {
	s := m.sty
	const keyW = 11
	group := func(g helpGroup) []string {
		out := []string{" " + s.section.Render(g.title)}
		for _, k := range g.keys {
			out = append(out, "  "+s.key.Render(pad(k[0], keyW))+s.dim.Render(k[1]))
		}
		return out
	}
	var leftCol, rightCol []string
	half := len(helpGroups) / 2
	for i, g := range helpGroups {
		lines := append(group(g), "")
		if i < half {
			leftCol = append(leftCol, lines...)
		} else {
			rightCol = append(rightCol, lines...)
		}
	}
	colW := 40
	var out []string
	out = append(out, "")
	if w >= 2*colW-2 {
		for i := 0; i < max(len(leftCol), len(rightCol)); i++ {
			var a, b string
			if i < len(leftCol) {
				a = leftCol[i]
			}
			if i < len(rightCol) {
				b = rightCol[i]
			}
			out = append(out, fit(a, colW)+b)
		}
	} else {
		out = append(out, leftCol...)
		out = append(out, rightCol...)
	}
	note := "Nothing changes until you press s and confirm. Unticking something installed removes it on apply."
	for _, l := range wrapLines(s.dim, note, max(10, w-2), 3) {
		out = append(out, " "+l)
	}
	return out
}
