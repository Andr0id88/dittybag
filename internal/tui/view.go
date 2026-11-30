package tui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/Andr0id88/kgear/internal/plan"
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

// applyCount is what apply would do now; see computeCounts.
type applyCount struct {
	install, update, remove, errs int
	ok                            bool
	// checking is set while an item's state is being looked up (see
	// Model.checking); the header then says checking… instead of counts.
	checking bool
}

// applyCounts is the cached applyCount, computed fresh when the cache is
// stale.
func (m Model) applyCounts() (install, update, remove, errs int, ok bool) {
	c := m.cachedCounts()
	return c.install, c.update, c.remove, c.errs, c.ok
}

// cachedCounts is applyCounts as one value.
func (m Model) cachedCounts() applyCount {
	if !m.countsOK {
		return m.computeCounts()
	}
	return m.counts
}

// computeCounts counts the planner's actions: CLIs to install (nothing
// managed yet) or update (a managed version exists), CLIs removed (once per
// tool), and krew plugins, helm repos and helm plugins installed or removed,
// and the plan's errors (the confirm screen opens for those too). ok is
// false until the state is known.
func (m Model) computeCounts() applyCount {
	if m.st == nil {
		return applyCount{}
	}
	var install, update, remove int
	// A CLI whose releases are still being fetched has no target yet; it
	// is left out rather than counted as an error.
	cfg, checking := m.draft, m.loading && len(m.stale) > 0
	for name := range m.draft.CLIs {
		if m.checking(itemKey{kindCLI, name}) {
			if cfg == m.draft {
				cfg = cloneConfig(m.draft)
			}
			delete(cfg.CLIs, name)
			checking = true
		}
	}
	p := plan.Build(cfg, *m.st, plan.Apply, m.Removals())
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
		case plan.BootstrapKrew, plan.KrewInstall, plan.HelmPluginInstall:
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
	return applyCount{install, update, remove, len(p.Errors), true, checking}
}

// tabBadge is the count after a tab's name: what is in the config, or on
// the Health tab the checks that need a look; "" shows none.
func (m Model) tabBadge(tab int) string {
	switch tab {
	case tabCLIs:
		return fmt.Sprint(len(m.draft.CLIs))
	case tabKrew:
		return fmt.Sprint(len(m.draft.Krew.Plugins))
	case tabRepos:
		return fmt.Sprint(len(m.draft.Helm.Repos))
	case tabPlugins:
		return fmt.Sprint(len(m.draft.Helm.Plugins))
	case tabHealth:
		return m.healthBadge()
	}
	return "" // Home counts nothing; its steps say what is due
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

// firstRunReminder is the line above the CLIs table until the first
// apply or save; the welcome said the rest.
const firstRunReminder = "Nothing saved yet: s applies, w keeps your selection without installing."

// bannerLines is the first-run reminder above the CLIs table, one dim
// line.
func (m Model) bannerLines(w int) []string {
	if !m.d.FirstRun || m.tab != tabCLIs {
		return nil
	}
	return []string{" " + m.sty.dim.Render(truncate(firstRunReminder, max(10, w-2)))}
}

// bodyHeight is the number of lines inside the frame.
func (m Model) bodyHeight() int {
	_, body := m.frame()
	return body.h
}

// pageTop is the blank line above a full-body page (help, confirm,
// applying, result, cron, takeover) when the body has room for it.
func (m Model) pageTop() int {
	if m.bodyHeight() >= sectionGapMinBody {
		return 1
	}
	return 0
}

// pageHeight is the lines a full-body page shows under its top line.
func (m Model) pageHeight() int { return max(1, m.bodyHeight()-m.pageTop()) }

// listHeight is the number of table lines (rows and section headers) that
// fit.
// It is the browse screen's height in every mode, so a resize or a state
// message while another screen is open scrolls the table as browse would.
func (m Model) listHeight() int {
	b := m
	b.mode = modeBrowse
	return b.layout().rows.h
}

// View renders the screen.
func (m Model) View() tea.View {
	l := m.layout()
	lines := m.screenLines()
	for i, ln := range lines {
		if lipgloss.Width(ln) > l.x+l.width {
			lines[i] = ansi.Truncate(ln, l.x+l.width, "")
		}
	}
	if len(lines) > l.height {
		lines = lines[:l.height]
	}
	v := tea.NewView(strings.Join(lines, "\n"))
	v.AltScreen = true
	if m.d.Mouse {
		v.MouseMode = tea.MouseModeCellMotion // no events on plain movement
	}
	v.WindowTitle = "kgear"
	return v
}

// screenLines are the screen's lines before View's safety clamp; tests
// check them so a layout that does not fit fails instead of being cut.
// The frame is drawn l.width wide and shifted right by the margin l.x.
func (m Model) screenLines() []string {
	l := m.layout()
	lines := make([]string, 0, l.height)
	lines = append(lines, m.headerLine())
	if l.framed {
		lines = append(lines, m.topBorder(l))
	} else {
		lines = append(lines, m.tabsLine(l), m.tabRule(l))
	}
	lines = append(lines, m.bodyLines(l)...)
	lines = append(lines, m.bottomRule(l), m.messageLine(), m.keyBar())
	if l.x > 0 {
		pad := strings.Repeat(" ", l.x) // plain spaces: no background fill
		for i := range lines {
			lines[i] = pad + lines[i]
		}
	}
	return lines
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
	parts := []summaryPart{{fmt.Sprintf("%d in config", managed), s.dim, 2}}
	c := m.cachedCounts()
	switch run, ok := m.runSummary(); {
	case ok:
		parts = append(parts, run...)
	case c.checking || (!c.ok && m.loading):
		parts = append(parts, summaryPart{"checking…", s.dim, 9})
	default:
		parts = append(parts, m.countParts(c)...)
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

// runSummary is the header's word on an apply: applying… while it runs and
// its outcome on the result screen (also behind the takeover commands
// opened from it), where the plan counts from before the run would be
// stale. ok is false elsewhere.
func (m Model) runSummary() ([]summaryPart, bool) {
	s := m.sty
	r := m.run
	switch {
	case m.mode == modeApplying:
		return []summaryPart{{"applying…", s.accent, 9}}, true
	case m.mode == modeResult, m.mode == modeTakeover && m.tk.back == modeResult:
	default:
		return nil, false
	}
	switch {
	case r.saveErr != nil:
		return []summaryPart{{"nothing changed", s.err, 9}}, true
	case r.skipped:
		return []summaryPart{{"cancelled", s.warn, 9}}, true
	case r.err != nil:
		return []summaryPart{{"apply failed", s.err, 9}}, true
	}
	// The same outcome as the result banner: green only when all went.
	parts := []summaryPart{{plural(len(r.res.Done), "change", "changes"), s.tone(r.outcome()), 9}}
	if n := len(r.res.Failed); n > 0 {
		parts = append(parts, summaryPart{fmt.Sprintf("%d failed", n), s.err, 9})
	}
	if n := len(r.notRun()); n > 0 {
		parts = append(parts, summaryPart{fmt.Sprintf("%d not run", n), s.warn, 9})
	}
	if r.cancelled {
		parts = append(parts, summaryPart{"cancelled", s.warn, 9})
	}
	return parts, true
}

// countParts are the header's counts of what apply would do.
func (m Model) countParts(c applyCount) []summaryPart {
	s := m.sty
	inst, upd, rm, errs := c.install, c.update, c.remove, c.errs
	var parts []summaryPart
	if c.ok && inst+upd+rm+errs == 0 {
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
		left := " " + s.brand.Render("kgear")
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
	return " " + s.brand.Render("kgear")
}

// tabLabelN is a tab's name and, when withCount, its badge, styled for
// active or idle.
// The active tab is a filled pill with its count quieter inside it; the
// others are plain.
func (m Model) tabLabelN(i int, name string, withCount bool) string {
	s := m.sty
	b := m.tabBadge(i)
	if !withCount {
		b = ""
	}
	if i == m.tab {
		if b == "" {
			return s.tabActive.Render(" " + name + " ")
		}
		return s.tabActive.Render(" "+name+" ") + s.tabActiveDim.Render(b+" ")
	}
	cs := s.faint
	if i == tabHealth && b == "!" {
		cs = s.warn.Bold(true)
	}
	if b == "" {
		return " " + s.tabIdle.Render(name) + " "
	}
	return " " + s.tabIdle.Render(name) + " " + cs.Render(b) + " "
}

// tabVariant is one way of labelling the tabs.
type tabVariant struct {
	names []string
	count bool
}

// tabVariants are tried in order until the labels fit: full names, short
// names, short names without counts.
var tabVariants = []tabVariant{{tabNames, true}, {tabShort, true}, {tabShort, false}}

// pickTabs is the first variant whose labels, gap cells apart plus lead
// cells, fit in limit; else the last.
func (m Model) pickTabs(limit, gap, lead int) tabVariant {
	for _, v := range tabVariants {
		total := lead
		for i, n := range v.names {
			total += lipgloss.Width(m.tabLabelN(i, n, v.count))
			if i > 0 {
				total += gap
			}
		}
		if total <= limit {
			return v
		}
	}
	return tabVariants[len(tabVariants)-1]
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

// tabSpans lays out the tab labels: in the top border when framed (full
// names, else short ones, else short ones without counts, ending before the
// details separator so its tee is drawn), else on their own line.
func (m Model) tabSpans(l layout) (labels []string, spans []rect) {
	w := l.width
	if !l.framed {
		x := 1
		v := m.pickTabs(w-1, 1, 1)
		for i, name := range v.names {
			label := m.tabLabelN(i, name, v.count)
			lw := lipgloss.Width(label)
			labels = append(labels, label)
			spans = append(spans, rect{x: x, y: l.tabsY, w: lw, h: 1})
			x += lw + 1
		}
		return labels, spans
	}
	limit := w - 2
	if sx := l.sepX(); sx > 0 {
		limit = sx
	} else if m.tab == tabHome && m.wide() {
		// Home has no pane, but its labels are the ones the other tabs
		// fit before theirs, so switching tabs does not reflow them.
		limit = l.body.x + l.body.w - detailsWidth(w) - 1
	}
	pick := m.pickTabs(limit, 2, 1)
	x := 1
	for i, name := range pick.names {
		label := m.tabLabelN(i, name, pick.count)
		lw := lipgloss.Width(label)
		if i > 0 {
			if x+2+lw > w-2 {
				break
			}
			x += 2
		}
		if x+lw > w-2 {
			break
		}
		labels = append(labels, label)
		spans = append(spans, rect{x: x, y: l.tabsY, w: lw, h: 1})
		x += lw
	}
	return labels, spans
}

// topBorder is the panel's top edge with the tabs drawn into it.
func (m Model) topBorder(l layout) string {
	s := m.sty
	w := l.width
	var b strings.Builder
	b.WriteString(s.rule.Render("╭"))
	x := 1
	for i, label := range l.tabLabels {
		if i > 0 {
			b.WriteString(s.rule.Render("──"))
		}
		b.WriteString(label)
		x = l.tabs[i].x + l.tabs[i].w
	}
	b.WriteString(m.junction(w-1-x, x, l.sepX(), "┬"))
	b.WriteString(s.rule.Render("╮"))
	return b.String()
}

// tabsLine is the unframed tab bar.
func (m Model) tabsLine(l layout) string {
	var b strings.Builder
	b.WriteString(" ")
	for _, label := range l.tabLabels {
		b.WriteString(label + " ")
	}
	return b.String()
}

// tabRule is the unframed rule under the tabs, accented under the active
// one.
func (m Model) tabRule(l layout) string {
	s := m.sty
	w := max(1, m.width)
	if m.tab >= len(l.tabs) {
		return s.rule.Render(strings.Repeat("─", w))
	}
	at := l.tabs[m.tab]
	x, aw := at.x, at.w
	if x >= w {
		return s.rule.Render(strings.Repeat("─", w))
	}
	aw = min(aw, w-x)
	return s.rule.Render(strings.Repeat("─", x)) + s.ruleActive.Render(strings.Repeat("━", aw)) +
		s.rule.Render(strings.Repeat("─", max(0, w-x-aw)))
}

// listInfo is the filter and position note on the bottom rule.
func (m Model) listInfo(l layout) string {
	if !m.listMode() || m.tab == tabHome {
		return ""
	}
	rows := m.visibleRows()
	var info []string
	if q := m.filter[m.tab]; q != "" {
		info = append(info, fmt.Sprintf("filter %q: %d", q, len(rows)))
	}
	ents := m.entries(rows)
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
		left = m.helpPage(l.list.w, m.pageHeight())
	case modeDetails:
		left = paneLines(m.detailsLines(l.list.w-2), l.list.w, l.list.h)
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
	case modeCron:
		left = m.page(m.cronScreen())
	case modeTakeover:
		left = m.takeoverPage()
	case modeWelcome:
		left = m.welcomeLines(l.list.w, l.list.h)
	default:
		if m.tab == tabHome {
			left = m.homeLines(l.list.w, l.list.h)
		} else {
			left = m.listLines(l)
		}
	}
	switch m.mode {
	case modeHelp, modeConfirm, modeApplying, modeResult, modeCron, modeTakeover:
		left = append(make([]string, m.pageTop()), left...)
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
		box := m.boxLines(m.addTitle(), m.addLines(), o.w, o.h)
		blank := strings.Repeat(" ", l.list.w)
		for i, bl := range box {
			if y := o.y - l.list.y + i; y >= 0 && y < len(left) {
				left[y] = splice(blank, bl, o.x-l.list.x) // no rows beside the box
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
	pad := strings.Repeat(" ", padX(l.framed))
	out := make([]string, len(left))
	for i, ln := range left {
		ln = pad + ln + pad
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
			return append(out, m.sty.dim.Render(fmt.Sprintf("  nothing matches %q; esc clears the filter", q)))
		}
		if m.st == nil || m.mode == modeAdd || !m.emptyHintFits() {
			return out // still looking, the add dialog covers it, or a note says why
		}
		return append(out, m.emptyState(l.list.w, l.list.h-len(out))...)
	}
	out = append(out, m.titlesLine(m.tab, l.nameW, l.colW))
	ents := m.entries(rows)
	counts := map[int]int{}
	for _, r := range rows {
		counts[r.section]++
	}
	from, to := window(ents, m.offset[m.tab], l.rows.h)
	for _, e := range ents[from:to] {
		if e.gap {
			out = append(out, "")
			continue
		}
		if e.row < 0 {
			out = append(out, m.sectionLine(m.tab, e.section, counts[e.section], l.list.w))
			continue
		}
		out = append(out, m.renderRow(rows[e.row], e.row == m.cursor[m.tab], l.nameW, l.colW, l.list.w))
	}
	return out
}

// emptyHints are each tab's empty state: what the tab is for, and the key
// that adds something (with the words after it).
var emptyHints = [numTabs]struct{ what, key, after string }{
	tabCLIs:    {"The CLIs kgear can install show up here.", "r", "to check this machine again"},
	tabKrew:    {"Krew plugins add commands to kubectl.", "r", "to check again once the krew index is in"},
	tabRepos:   {"No Helm repositories yet. Add a name and chart repository URL.", "a", "to add a repository"},
	tabPlugins: {"Helm plugins you add are kept on every apply.", "a", "to add one"},
	tabHealth:  {"Health checks show up here.", "r", "to run them"},
}

// emptyHintFits reports whether an empty tab may show its hint: not when
// its state could not be read (the error note says why it is empty), and on
// the Krew tab not under any note (krew missing, the index loading).
func (m Model) emptyHintFits() bool {
	switch m.tab {
	case tabKrew:
		return m.st.KrewErr == nil && (!m.st.KrewPresent || (m.krewIdxErr == nil && len(m.notes(m.tab, nil, m.inner().w)) == 0))
	case tabRepos, tabPlugins:
		return m.st.HelmErr == nil
	}
	return true
}

// emptyState is a tab with no rows: two lines centred in w by h.
func (m Model) emptyState(w, h int) []string {
	s := m.sty
	e := emptyHints[m.tab]
	if m.tab == tabKrew && m.st != nil && !m.st.KrewPresent {
		e.what = "Set up krew to browse and install kubectl plugins."
		if m.draft.Krew.Enabled || len(m.draft.Krew.Plugins) > 0 {
			e.key, e.after = "s", "to review setup and install"
		} else if m.canSetupKrew() {
			e.key, e.after = "enter", "to select krew and its kubectl dependency"
		} else {
			e.key, e.after = "r", "to check setup again"
		}
	}
	lines := []string{
		s.dim.Render(truncate(e.what, w)),
		s.dim.Render("press ") + s.keyBadge(e.key, false) + " " + s.dim.Render(e.after),
	}
	out := make([]string, max(0, (h-len(lines))/2))
	for _, l := range lines {
		out = append(out, strings.Repeat(" ", max(0, (w-lipgloss.Width(l))/2))+l)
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
	case m.mode == modeAsk:
		return " " + s.warn.Bold(true).Render(truncate(m.ask.prompt, w-2))
	case m.mode == modeFilter:
		return " " + m.input.View()
	case m.status != "":
		return " " + s.tone(m.tone).Render(truncate(m.status, w-2))
	case m.loading:
		return " " + m.spin.View() + " " + s.dim.Render("checking versions...")
	}
	if r, ok := m.currentRow(); ok && r.desc != "" && m.mode == modeBrowse {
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
		if m.helpScrolls() {
			return []keyItem{{"j/k", "scroll", false}, {"", "any other key closes", false}}
		}
		return []keyItem{{"", "press any key to close", false}}
	case modeAsk:
		return []keyItem{{"y", m.ask.yesLabel, false}, {"any key", "back", false}}
	case modeFilter:
		return []keyItem{{"enter", "keep filter", false}, {"esc", "clear", false}}
	case modeDetails:
		return []keyItem{{"j/k", "previous, next", false}, {"esc", "back", false}}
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
		out := []keyItem{{"ctrl+c", "cancel", false}}
		if m.run.cancelled {
			out = []keyItem{{"ctrl+c", "quit now", false}}
		}
		if m.run.ch != nil && m.applyScrolls() {
			out = append(out, keyItem{"j/k", "scroll", false})
			if !m.run.follow {
				out = append(out, keyItem{"G", "follow", false})
			}
		}
		return out
	case modeResult:
		if m.run.saveErr != nil {
			return []keyItem{{"enter", "back", false}}
		}
		out := []keyItem{{"enter", "continue", true}}
		if m.offersTakeover() {
			out[0].label = "finish handover"
			out = append(out, keyItem{"esc", "later", false})
			out = append(out, keyItem{"t", "old copies", false})
		}
		return append(out, keyItem{"q", "quit", false}, keyItem{"j/k", "scroll", false})
	case modeCron:
		switch {
		case m.cronAsk.refusal != nil:
			return []keyItem{{"esc", "back", false}}
		case m.cronAsk.install:
			return []keyItem{{"y", "install", true}, {"n", "back", false}}
		}
		return []keyItem{{"y", "remove", true}, {"n", "back", false}}
	case modeTakeover:
		if m.tk.commands == "" {
			return []keyItem{{"r", "recheck", true}, {"esc", "back", false}}
		}
		return []keyItem{{"c", "copy commands", true}, {"r", "recheck", false}, {"j/k", "scroll", false}, {"g/G", "top, end", false}, {"esc", "back", false}}
	case modeWelcome:
		return []keyItem{{"any key", "continue", true}, {"q", "quit", false}}
	}
	switch m.tab {
	case tabHome:
		return m.homeKeys()
	case tabHealth:
		return m.healthKeys()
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
			out = append(out, keyItem{"enter", "versions", false})
			if r.ticked {
				out = append(out, keyItem{"p", "policy", false})
			}
			if m.bump(r.name).changed {
				out = append(out, keyItem{"u", "update", false})
			}
		}
	case tabKrew:
		if m.canSetupKrew() {
			out = append(out, keyItem{"enter", "set up krew", true})
		}
	case tabRepos:
		out = append(out, keyItem{"a", "add repository", true})
	case tabPlugins:
		out = append(out, keyItem{"a", "add plugin", true})
	}
	inst, upd, rm, errs, known := m.applyCounts()
	switch {
	case m.dirty():
		out = append(out, keyItem{"s", "apply", true})
	case !known || inst+upd+rm+errs > 0:
		out = append(out, keyItem{"s", "apply", false})
	}
	if len(m.undo) > 0 {
		out = append(out, keyItem{"ctrl+z", "undo", false})
	}
	if ok && !m.wide() {
		out = append(out, keyItem{"i", "details", false})
	}
	out = append(out, keyItem{"/", "filter", false})
	if m.filter[m.tab] != "" {
		out = append(out, keyItem{"esc", "clear filter", false})
	}
	out = append(out, keyItem{"r", "recheck", false}, keyItem{"tab", "next tab", false}, keyItem{"q", "quit", false})
	return out
}

// keyBar draws the key items that fit, always ending in "? help" where
// help is available.
func (m Model) keyBar() string {
	w := max(1, m.width)
	items := m.keyItems()
	render := m.keyText
	var tail []string
	if m.mode == modeBrowse {
		tail = []string{render(keyItem{"?", "help", false})}
	}
	for {
		var parts []string
		for _, it := range items {
			parts = append(parts, render(it))
		}
		line := " " + strings.Join(append(parts, tail...), "  ")
		if lipgloss.Width(line) <= w {
			return line
		}
		if len(items) == 0 {
			return ""
		}
		// Drop the least important key, the last of equals; outside browse
		// that is simply the last one.
		drop := len(items) - 1
		if m.mode == modeBrowse {
			prio := browsePrio
			switch m.tab {
			case tabHealth:
				prio = healthPrio
			case tabHome:
				prio = homePrio
			}
			for i, it := range items {
				if prio[it.key] >= prio[items[drop].key] {
					drop = i
				}
			}
		}
		items = slices.Delete(slices.Clone(items), drop, drop+1)
	}
}

// keyText is one key bar item: the key as a badge, its label dim (the
// accent for the thing to do next).
func (m Model) keyText(it keyItem) string {
	s := m.sty
	switch {
	case it.key == "":
		return s.dim.Render(it.label)
	case it.hot:
		return s.keyBadge(it.key, true) + " " + s.accentBold.Render(it.label)
	}
	return s.keyBadge(it.key, false) + " " + s.dim.Render(it.label)
}

// browsePrio orders the browse keys for a narrow key bar: the highest
// number gives way first.
var browsePrio = map[string]int{
	"space": 1, "s": 1, "a": 2, "esc": 2, "ctrl+z": 2,
	"enter": 3, "u": 3, "p": 4, "c": 4, "i": 5, "/": 6, "r": 7, "tab": 8, "q": 9,
}

// healthPrio is browsePrio for the Health tab, where running the checks
// again matters more than filtering.
var healthPrio = map[string]int{
	"enter": 1, "c": 2, "r": 3, "s": 4, "esc": 4, "ctrl+z": 5, "i": 6, "/": 7, "tab": 8, "q": 9,
}

// healthKeys are the browse keys of the Health tab: its rows are not
// ticked, so space, A, N, u and p are left out.
func (m Model) healthKeys() []keyItem {
	var out []keyItem
	r, ok := m.currentRow()
	switch {
	case ok && r.key.kind == kindCron && m.cron == cronOn:
		out = append(out, keyItem{"enter", "remove cron", false})
	case ok && r.key.kind == kindCron && m.cron == cronOff:
		out = append(out, keyItem{"enter", "install cron", false})
	case ok && m.takeoverRow(r):
		out = append(out, keyItem{"enter", "show commands", false})
	}
	if ok {
		if c, found := m.check(r); found && c.Fix != "" {
			out = append(out, keyItem{"c", "copy fix", false})
		} else {
			out = append(out, keyItem{"c", "copy", false})
		}
	}
	inst, upd, rm, errs, known := m.applyCounts()
	switch {
	case m.dirty():
		out = append(out, keyItem{"s", "apply", true})
	case known && inst+upd+rm+errs > 0:
		out = append(out, keyItem{"s", "apply", false})
	}
	if len(m.undo) > 0 {
		out = append(out, keyItem{"ctrl+z", "undo", false})
	}
	if ok && !m.wide() {
		out = append(out, keyItem{"i", "details", false})
	}
	out = append(out, keyItem{"/", "filter", false})
	if m.filter[m.tab] != "" {
		out = append(out, keyItem{"esc", "clear filter", false})
	}
	return append(out, keyItem{"r", "run checks", false}, keyItem{"tab", "next tab", false}, keyItem{"q", "quit", false})
}

// helpGroup is a titled set of keys on the help screen.
type helpGroup struct {
	title string
	keys  [][2]string
}

// helpGroups are the help screen's groups; the first helpLeft groups form
// the left column.
var helpGroups = []helpGroup{
	{"Move", [][2]string{
		{"j k  ↑ ↓", "move"},
		{"g G", "first, last row"},
		{"pgup pgdn", "page (ctrl+u, ctrl+d)"},
		{fmt.Sprintf("tab 1-%d", numTabs), "switch tab (h, l)"},
		{"mouse", "click row or tab, wheel"},
	}},
	{"Select", [][2]string{
		{"space", "tick or untick (x)"},
		{"A N", "tick, untick all shown"},
		{"enter v", "pick an exact version"},
		{"enter", "Home: do the next step"},
		{"enter", "Health: cron, old copies"},
		{"p", "cycle pin, minor, latest"},
		{"u U", "update in major (U: all)"},
		{"a", "add a helm repo or plugin"},
	}},
	{"View", [][2]string{
		{"/", "filter; esc clears"},
		{"i", "details of the row"},
		{"o", "open its web page"},
		{"c", "copy path, URL or fix"},
		{"r", "recheck, reload config"},
		{"T", "next theme"},
	}},
	{"Apply", [][2]string{
		{"s", "review and apply"},
		{"w", "save, install nothing"},
	}},
	{"Other", [][2]string{
		{"ctrl+z", "undo"},
		{"ctrl+y", "redo"},
		{"q", "quit"},
		{"?", "this help"},
	}},
}

const helpLeft = 2

// helpColW is the width of one help column.
const helpColW = 38

// helpLines lays the key groups out in two columns where they fit, else
// one.
func (m Model) helpLines(w int) []string {
	s := m.sty
	const keyW = 11
	cw := w - 1
	if w >= 2*helpColW-2 {
		cw = helpColW - 3
	}
	group := func(col []string, g helpGroup) []string {
		if len(col) > 0 {
			col = append(col, "") // a blank line between groups
		}
		col = append(col, m.ruleTitle(1, s.section.Render(g.title), cw))
		for _, k := range g.keys {
			col = append(col, "  "+s.key.Render(pad(k[0], keyW))+s.dim.Render(truncate(k[1], max(1, w-keyW-2))))
		}
		return col
	}
	var leftCol, rightCol []string
	for i, g := range helpGroups {
		if i < helpLeft {
			leftCol = group(leftCol, g)
		} else {
			rightCol = group(rightCol, g)
		}
	}
	var out []string
	if w >= 2*helpColW-2 {
		for i := 0; i < max(len(leftCol), len(rightCol)); i++ {
			var a, b string
			if i < len(leftCol) {
				a = leftCol[i]
			}
			if i < len(rightCol) {
				b = rightCol[i]
			}
			out = append(out, fit(a, helpColW)+" "+b)
		}
	} else {
		out = append(out, leftCol...)
		out = append(out, "")
		out = append(out, rightCol...)
	}
	out = append(out, "")
	note := "Nothing changes until s and y. Unticking installed items removes them."
	for _, l := range wrapLines(s.dim, note, max(10, w-2), 3) {
		out = append(out, " "+l)
	}
	return out
}

// helpScrolls reports whether the help is taller than the body.
func (m Model) helpScrolls() bool {
	l := m.layout()
	return len(m.helpLines(l.list.w)) > m.pageHeight()
}

// helpPage is the visible part of the help, h lines.
func (m Model) helpPage(w, h int) []string {
	lines := m.helpLines(w)
	if len(lines) <= h {
		return lines
	}
	off := max(0, min(m.helpOff, len(lines)-h))
	out := slices.Clone(lines[off : off+h])
	if rest := len(lines) - off - h; rest > 0 {
		out[h-1] = "  " + m.sty.dim.Render(fmt.Sprintf("... %d more lines, j/k scroll", rest+1))
	}
	return out
}

// updateHelp scrolls a help taller than the window; any other key closes it.
func (m Model) updateHelp(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	l := m.layout()
	h := m.pageHeight()
	n := len(m.helpLines(l.list.w)) - h
	if n > 0 {
		step := map[string]int{"j": 1, "down": 1, "k": -1, "up": -1,
			"pgdown": h - 1, "ctrl+d": h - 1, "pgup": 1 - h, "ctrl+u": 1 - h}
		if d, ok := step[msg.String()]; ok {
			m.helpOff = max(0, min(n, m.helpOff+d))
			return m, nil
		}
	}
	m.mode = modeBrowse
	return m, nil
}
