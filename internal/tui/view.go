package tui

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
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

// counts returns how many items are ticked and how many CLIs show an update.
func (m Model) counts() (selected, updates int) {
	selected = len(m.draft.CLIs) + len(m.draft.Krew.Plugins) + len(m.draft.Helm.Repos) + len(m.draft.Helm.Plugins)
	if m.st == nil {
		return selected, 0
	}
	for name, pol := range m.draft.CLIs {
		cs := m.st.CLIs[name]
		if cs.Err != nil || cs.Active == nil {
			continue
		}
		if target, _, ok := pol.Resolve(cs.Available, cs.Active); ok && cs.Active.Less(target) {
			updates++
		}
	}
	return selected, updates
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

// Fixed screen lines: title, tabs, rule above the body; rule, status and
// footer below it.
const chromeLines = 6

func (m Model) bannerLines() []string {
	if !m.d.FirstRun || m.mode == modeHelp { // help needs the room
		return nil
	}
	n := len(m.d.Adopted)
	var text string
	if n == 0 {
		text = "First run: nothing found on this machine, so a starter set is ticked. Review and press s to apply."
	} else {
		noun := "tools"
		if n == 1 {
			noun = "tool"
		}
		text = fmt.Sprintf("First run: found %d %s already on this machine and ticked them. Review and press s to apply.", n, noun)
	}
	w := max(10, m.width-2)
	wrapped := lipgloss.Wrap(text, w, " ")
	var out []string
	for _, l := range strings.Split(wrapped, "\n") {
		out = append(out, " "+m.sty.banner.Render(strings.TrimRight(l, " ")))
	}
	return out
}

// bodyHeight is what is left for the tab's content.
func (m Model) bodyHeight() int {
	return max(1, m.height-chromeLines-len(m.bannerLines()))
}

// listHeight is the number of table rows that fit.
func (m Model) listHeight() int {
	rows := m.visibleRows()
	return max(1, m.bodyHeight()-len(m.notes(m.tab, rows))-1) // -1: column titles
}

// View renders the screen.
func (m Model) View() tea.View {
	w := m.width
	var lines []string
	lines = append(lines, m.titleLine(), m.tabsLine())
	lines = append(lines, m.tabRule())
	lines = append(lines, m.bannerLines()...)

	body := m.body()
	h := m.bodyHeight()
	if len(body) > h {
		body = body[:h]
	}
	for len(body) < h {
		body = append(body, "")
	}
	lines = append(lines, body...)
	lines = append(lines, m.bottomRule(), m.statusLine(), m.footer())

	fit := lipgloss.NewStyle().MaxWidth(w)
	for i, l := range lines {
		if lipgloss.Width(l) > w {
			lines[i] = fit.Render(l)
		}
	}
	if len(lines) > m.height {
		lines = lines[:m.height]
	}
	v := tea.NewView(strings.Join(lines, "\n"))
	v.AltScreen = true
	v.WindowTitle = "dittybag"
	return v
}

func (m Model) titleLine() string {
	s := m.sty
	left := " " + s.brand.Render("dittybag")
	hints := []string{"tab switch", "space toggle", "s apply", "? help"}
	for len(hints) > 0 {
		right := s.dim.Render(strings.Join(hints, " · ")) + " "
		if gap := m.width - lipgloss.Width(left) - lipgloss.Width(right); gap >= 2 {
			return left + strings.Repeat(" ", gap) + right
		}
		hints = hints[:len(hints)-1]
	}
	return left
}

// tabSpans returns each tab's label and its start column.
func (m Model) tabSpans() (labels []string, starts []int) {
	x := 1
	for i, name := range tabNames {
		label := fmt.Sprintf(" %s %d ", name, m.tabCount(i))
		labels = append(labels, label)
		starts = append(starts, x)
		x += lipgloss.Width(label) + 1
	}
	return labels, starts
}

func (m Model) tabsLine() string {
	s := m.sty
	var b strings.Builder
	b.WriteString(" ")
	for i := range tabNames {
		name, count := tabNames[i], fmt.Sprintf("%d", m.tabCount(i))
		if i == m.tab {
			b.WriteString(" " + s.tabActive.Render(name) + " " + s.accent.Render(count) + " ")
		} else {
			b.WriteString(" " + s.tabIdle.Render(name) + " " + s.faint.Render(count) + " ")
		}
		b.WriteString(" ")
	}
	return b.String()
}

func (m Model) tabRule() string {
	s := m.sty
	labels, starts := m.tabSpans()
	a, aw := starts[m.tab], lipgloss.Width(labels[m.tab])
	w := m.width
	if a >= w {
		return s.rule.Render(strings.Repeat("─", w))
	}
	aw = min(aw, w-a)
	return s.rule.Render(strings.Repeat("─", a)) + s.ruleActive.Render(strings.Repeat("━", aw)) +
		s.rule.Render(strings.Repeat("─", max(0, w-a-aw)))
}

func (m Model) bottomRule() string {
	s := m.sty
	n := len(m.visibleRows())
	h := m.listHeight()
	var info string
	if q := m.filter[m.tab]; q != "" {
		info = fmt.Sprintf("filter %q: %d", q, n)
	}
	if n > h && (m.mode == modeBrowse || m.mode == modeFilter) {
		off := m.offset[m.tab]
		pos := fmt.Sprintf("%d-%d of %d", off+1, min(n, off+h), n)
		if info != "" {
			info += " · " + pos
		} else {
			info = pos
		}
	}
	if info == "" || lipgloss.Width(info)+6 > m.width {
		return s.rule.Render(strings.Repeat("─", m.width))
	}
	left := m.width - lipgloss.Width(info) - 4
	return s.rule.Render(strings.Repeat("─", left)) + " " + s.dim.Render(info) + " " + s.rule.Render("──")
}

func (m Model) statusLine() string {
	s := m.sty
	if l := m.flowStatus(); l != "" {
		return l
	}
	switch {
	case m.mode == modeQuit:
		return " " + s.warn.Bold(true).Render("Discard changes? [y/N]")
	case m.mode == modeFilter:
		return " " + m.input.View()
	case m.status != "":
		return " " + s.tone(m.tone).Render(truncate(m.status, m.width-2))
	case m.loading:
		return " " + m.spin.View() + " " + s.dim.Render("checking versions...")
	}
	if r, ok := m.currentRow(); ok && r.desc != "" && m.mode == modeBrowse {
		text := r.desc
		if r.key.kind == kindCLI && r.ticked {
			text += " · p cycles pin, minor, latest"
		}
		return " " + s.dim.Render(truncate(text, m.width-2))
	}
	return ""
}

func (m Model) footer() string {
	s := m.sty
	sel, upd := m.counts()
	noun := "updates"
	if upd == 1 {
		noun = "update"
	}
	sep := s.faint.Render(" · ")
	apply := s.key.Render("s") + s.dim.Render(" apply")
	if m.dirty() {
		apply = s.accentBold.Render("s apply")
	}
	last, lt := m.lastSyncText()
	return " " + s.text.Render(fmt.Sprintf("%d selected", sel)) + sep +
		s.tone(map[bool]tone{true: toneAccent, false: toneDim}[upd > 0]).Render(fmt.Sprintf("%d %s", upd, noun)) + sep +
		apply + sep + s.tone(lt).Render(last)
}

// body is the tab content, help or the add dialog.
func (m Model) body() []string {
	switch m.mode {
	case modeHelp:
		return m.helpLines()
	case modeAdd:
		return m.addLines()
	case modePicker:
		return m.pickerLines()
	case modeConfirm:
		return m.page(m.confirmLines())
	case modeApplying:
		return m.applyingLines()
	case modeResult:
		return m.page(m.resultLines())
	}
	rows := m.visibleRows()
	out := m.notes(m.tab, rows)
	if len(rows) == 0 {
		if q := m.filter[m.tab]; q != "" {
			out = append(out, m.sty.dim.Render(fmt.Sprintf("  nothing matches %q; esc clears the filter", q)))
		}
		return out
	}
	nameW, widths := layout(m.tab, rows, m.width)
	out = append(out, m.renderHeader(m.tab, nameW, widths))
	h := m.listHeight()
	off := max(0, min(m.offset[m.tab], len(rows)-h))
	for i := off; i < len(rows) && i < off+h; i++ {
		out = append(out, m.renderRow(rows[i], i == m.cursor[m.tab], nameW, widths))
	}
	return out
}

func (m Model) helpLines() []string {
	s := m.sty
	keys := [][2]string{
		{"tab / shift+tab", "switch tabs (or 1-4)"},
		{"j k / arrows", "move"},
		{"space", "tick or untick"},
		{"p", "cycle the CLI's policy: pin, minor, latest"},
		{"enter", "pick an exact version of the CLI"},
		{"a", "add a helm repo or plugin"},
		{"/", "filter this tab; esc clears"},
		{"r", "check versions again"},
		{"s", "review and apply the changes"},
		{"q", "quit"},
	}
	out := []string{"  " + s.bold.Render("Keys"), ""}
	for _, k := range keys {
		out = append(out, "  "+s.key.Render(pad(k[0], 18))+s.dim.Render(k[1]))
	}
	out = append(out, "", "  "+s.dim.Render("Nothing changes until you press s and confirm. Unticking something"),
		"  "+s.dim.Render("installed removes it on apply."), "", "  "+s.faint.Render("press any key to close"))
	return out
}
