package tui

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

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

// Fixed screen lines: title, tabs, rule above the body; rule, status and
// footer below it.
const chromeLines = 6

func (m Model) bannerLines() []string {
	if !m.d.FirstRun || m.mode == modeHelp { // help needs the room
		return nil
	}
	text := "First run: nothing found on this machine, so a starter set is ticked. Review and press s to apply."
	if found := adoptedSummary(m.d.Adopted); found != "" {
		text = "First run: found " + found + " on this machine. Nothing changes until you press s."
	}
	w := max(10, m.width-2)
	wrapped := lipgloss.Wrap(text, w, " ")
	var out []string
	for _, l := range strings.Split(wrapped, "\n") {
		out = append(out, " "+m.sty.banner.Render(strings.TrimRight(l, " ")))
	}
	return out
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

// footer counts what apply would do, then the apply key and the last sync.
// With nothing to apply, no errors and nothing to save the apply key is left
// out.
func (m Model) footer() string {
	s := m.sty
	var parts []string
	inst, upd, rm, errs, known := m.applyCounts()
	nothing := known && inst+upd+rm+errs == 0
	if nothing {
		parts = append(parts, s.dim.Render("nothing to apply"))
	}
	for _, c := range []struct {
		n    int
		verb string
		t    tone
	}{{inst, "install", toneAccent}, {upd, "update", toneAccent}, {rm, "remove", toneErr}} {
		if c.n > 0 {
			parts = append(parts, s.tone(c.t).Render(fmt.Sprintf("%d to %s", c.n, c.verb)))
		}
	}
	if errs > 0 {
		parts = append(parts, s.err.Render(count(errs, "error", "errors")))
	}
	switch {
	case m.dirty():
		parts = append(parts, s.accentBold.Render("s apply"))
	case !nothing:
		parts = append(parts, s.key.Render("s")+s.dim.Render(" apply"))
	}
	last, lt := m.lastSyncText()
	parts = append(parts, s.tone(lt).Render(last))
	return " " + strings.Join(parts, s.faint.Render(" · "))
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
