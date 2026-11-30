package tui

import (
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/Andr0id88/kgear/internal/config"
	"github.com/Andr0id88/kgear/internal/plan"
	"github.com/Andr0id88/kgear/internal/version"
)

// labelW is the width of the details pane's field labels.
const labelW = 10

// policyWords says a policy in plain words.
func policyWords(p config.Policy) string {
	switch p.Kind {
	case config.Pin:
		return "pinned to " + p.Pin.String()
	case config.TrackMinor:
		return fmt.Sprintf("%d.%d.x, patches only", p.Major, p.Minor)
	}
	return "latest release"
}

// detailsLines describes the row under the cursor in w cells. Everything
// comes from the model: state, draft, catalog and krew index.
func (m Model) detailsLines(w int) []string {
	s := m.sty
	r, ok := m.currentRow()
	if !ok {
		return []string{s.dim.Render("nothing selected")}
	}
	if r.key.kind == kindCheck || r.key.kind == kindCron {
		return m.healthDetails(r, w)
	}
	out := []string{s.accentBold.Render(truncate(r.name, w))}
	desc := r.desc
	if r.key.kind == kindRepo || r.key.kind == kindPlugin {
		desc = "" // their desc is the URL, shown as a field
	}
	if desc != "" {
		out = append(out, wrapLines(s.dim, desc, w, 3)...)
	}
	out = append(out, "")
	field := func(label string, st lipgloss.Style, value string) {
		out = append(out, detailField(s, w, label, st, value)...)
	}
	status := func(c cell) {
		if c.text != "" {
			field("status", s.tone(c.tone), c.text)
		}
	}
	switch r.key.kind {
	case kindCLI:
		m.cliDetails(r, w, field, status, &out)
	case kindKrew:
		ver := r.cells[0].text
		if ver == "" && m.st != nil && m.st.KrewErr == nil {
			ver = "not installed"
		}
		field("version", s.text, ver)
		status(r.cells[1])
	case kindRepo:
		field("url", s.text, r.desc)
		if m.st != nil {
			if have, ok := m.st.HelmRepos[r.name]; ok && have != r.desc {
				field("in helm", s.dim, have)
			}
		}
		status(r.cells[0])
	case kindPlugin:
		field("url", s.text, r.desc)
		field("version", s.text, r.cells[0].text)
		status(r.cells[1])
	}
	return append(out, m.keyLines(r, w)...)
}

func (m Model) cliDetails(r row, w int, field func(string, lipgloss.Style, string), status func(cell), out *[]string) {
	s := m.sty
	var cs plan.CLIState
	if m.st != nil {
		cs = m.st.CLIs[r.name]
	}
	pol, ticked := m.draft.CLIs[r.name]
	if ticked {
		field("policy", s.text, policyWords(pol))
	} else {
		field("policy", s.faint, "not managed")
	}
	if r.span.text != "" {
		field("status", s.faint, notInstalled)
	} else {
		status(r.cells[2])
	}
	*out = append(*out, m.versionLines(r.name, cs, w)...)
	if ticked && m.st != nil && cs.Err == nil {
		if target, _, ok := pol.Resolve(cs.Available, cs.Current()); ok {
			switch {
			case cs.Active != nil && *cs.Active == target:
				field("on apply", s.dim, "no change")
			case slices.Contains(cs.Installed, target):
				field("on apply", s.accent, "switch to "+target.String()+m.ageNote(cs, target))
			case cs.Active != nil && cs.Active.Less(target):
				field("on apply", s.accent, "update to "+target.String()+m.ageNote(cs, target))
			default:
				field("on apply", s.accent, "install "+target.String()+m.ageNote(cs, target))
			}
		}
		// A pin stays put; say how old the newer release of its major is.
		if pol.Kind == config.Pin && cs.Active != nil && *cs.Active == pol.Pin {
			if v, ok := newestStable(cs.Available, pol.Pin.Major); ok && pol.Pin.Less(v) {
				field("newer", s.dim, v.String()+m.ageNote(cs, v))
			}
		}
	}
	if ticked && pol.Kind != config.Pin && m.draft.MinAge > 0 {
		text := "sync waits " + ageWords(m.draft.MinAge) + " for new releases"
		if target, _, ok := pol.Resolve(cs.Available, cs.Current()); ok && (cs.Active == nil || *cs.Active != target) {
			if left, young := plan.WaitLeft(cs, target, m.draft.MinAge, m.now()); young {
				text += fmt.Sprintf(" (%s: %s)", target, strings.Replace(plan.DaysLeft(left), " ", " more ", 1))
			}
		}
		field("minAge", s.dim, text)
	}
	if !ticked && m.removing(r.key) {
		field("on apply", s.err, "remove every managed version")
	}
	if cs.Active != nil && m.d.BinDir != "" {
		field("path", s.text, strings.TrimRight(m.d.BinDir, "/")+"/"+r.name)
	}
	if cs.System != nil {
		head := "on this system:"
		if cs.Active != nil || len(cs.Installed) > 0 || ticked {
			head = "also on this system:"
		}
		*out = append(*out, s.label.Render(head))
		for _, l := range strings.Split(lipgloss.Wrap(systemText(cs.System), max(1, w-2), " /"), "\n") {
			*out = append(*out, "  "+s.text.Render(strings.TrimRight(l, " ")))
		}
	}
	if t, ok := m.d.Catalog.Get(r.name); ok {
		field("homepage", s.dim, t.Homepage)
	}
}

// maxNewest is how many releases that are not installed the details pane
// lists.
const maxNewest = 5

// versionLines is the details pane's versions list for a CLI: the active
// version marked ●, the other installed ones ○, newest first, then the
// newest releases that are not installed. Everything comes from the state:
// the TUI's Observe looks pinned tools up too, and nothing is fetched here.
func (m Model) versionLines(name string, cs plan.CLIState, w int) []string {
	s := m.sty
	now := m.now()
	// about is a version's channel and age, "stable · 3 days ago", in
	// room cells: with the short age ("3d") when the long one does not
	// fit, and without an age when neither does.
	about := func(v version.V, room int) string {
		out := channel(v)
		if a := releaseAge(now, cs.Released[v], false); a != "" {
			if len(out)+3+len(a) > room {
				a = releaseAge(now, cs.Released[v], true)
			}
			if len(out)+3+len(a) <= room { // else the channel alone
				out += " · " + a
			}
		}
		return out
	}
	room := func(v version.V, extra int) int { return w - labelW - 2 - len(v.String()) - 2 - extra }
	var items []string
	if cs.Active != nil {
		items = append(items, s.accentBold.Render("●")+" "+s.text.Render(cs.Active.String())+"  "+s.dim.Render("active · "+about(*cs.Active, room(*cs.Active, len("active · ")))))
	}
	inst := slices.Clone(cs.Installed)
	version.Sort(inst) // newest first
	for _, v := range inst {
		if cs.Active == nil || v != *cs.Active {
			items = append(items, s.faint.Render("○")+" "+s.dim.Render(v.String()+"  "+about(v, room(v, 0))))
		}
	}
	if cs.Active == nil && len(inst) > 0 {
		items = append(items, s.warn.Render("none active"))
	}
	var out []string
	label := func(i int, l string) string {
		if i == 0 {
			return s.label.Render(pad(l, labelW))
		}
		return strings.Repeat(" ", labelW)
	}
	if len(items) == 0 {
		items = []string{s.faint.Render("none installed")}
	}
	for i, it := range items {
		out = append(out, label(i, "versions")+it)
	}
	showPre := m.pick.tool == name && m.pick.showPre
	av := slices.Clone(cs.Available)
	version.Sort(av)
	n := 0
	for _, v := range av {
		if n == maxNewest {
			break
		}
		if slices.Contains(cs.Installed, v) || (v.IsPre() && !showPre) {
			continue
		}
		ch := channel(v)
		text := s.text.Render(v.String()) + "  " + s.tone(channelTone(ch)).Render(truncate(about(v, room(v, -2)), max(1, w-labelW-len(v.String())-2)))
		out = append(out, label(n, "available")+text)
		n++
	}
	return out
}

// ageNote is " · 3 days ago" for v when its release date is known.
func (m Model) ageNote(cs plan.CLIState, v version.V) string {
	if a := releaseAge(m.now(), cs.Released[v], false); a != "" {
		return " · " + a
	}
	return ""
}

// detailKeys are the keys that act on the row, for the pane's keys block:
// at most four, most useful first.
func (m Model) detailKeys(r row) []keyItem {
	var out []keyItem
	switch r.key.kind {
	case kindCheck, kindCron:
		return nil // the Health pane names its keys in its hints
	}
	if r.ticked {
		out = append(out, keyItem{"space", "untick", false})
	} else {
		out = append(out, keyItem{"space", "tick", false})
	}
	if r.key.kind == kindCLI {
		out = append(out, keyItem{"enter", "pick a version", false})
		if r.ticked {
			out = append(out, keyItem{"p", "change policy", false})
		}
		if m.bump(r.name).changed {
			out = append(out, keyItem{"u", "update in major", false})
		}
	}
	if m.rowURL(r) != "" {
		out = append(out, keyItem{"o", "open web page", false})
	}
	_, what := m.copyTarget(r)
	out = append(out, keyItem{"c", "copy " + what, false})
	return out[:min(4, len(out))]
}

// keyLines is the pane's keys block in w cells.
func (m Model) keyLines(r row, w int) []string {
	keys := m.detailKeys(r)
	if len(keys) == 0 {
		return nil
	}
	kw := 0
	for _, k := range keys {
		kw = max(kw, lipgloss.Width(k.key))
	}
	out := []string{""}
	for i, k := range keys {
		lead := strings.Repeat(" ", labelW)
		if i == 0 {
			lead = m.sty.label.Render(pad("keys", labelW))
		}
		// Labels line up after the widest key.
		gap := strings.Repeat(" ", 1+kw-lipgloss.Width(k.key))
		out = append(out, lead+m.sty.keyBadge(k.key, false)+gap+m.sty.dim.Render(truncate(k.label, max(1, w-labelW-kw-3))))
	}
	return out
}

// detailField is one labelled value of the details pane in w cells: beside
// the label when it fits, else wrapped on its own lines. An empty value
// is left out.
func detailField(s styles, w int, label string, st lipgloss.Style, value string) []string {
	if value == "" {
		return nil
	}
	if !strings.Contains(value, "\n") && lipgloss.Width(value) <= w-labelW {
		return []string{s.label.Render(pad(label, labelW)) + st.Render(value)}
	}
	// Too long beside the label (URLs, paths, errors): on its own lines.
	out := []string{s.label.Render(label)}
	for _, l := range strings.Split(lipgloss.Wrap(value, max(1, w-2), " /,"), "\n") {
		out = append(out, "  "+st.Render(strings.TrimRight(l, " ")))
	}
	return out
}

// systemText is a system copy's path and, when known, its version.
func systemText(c *plan.SystemCopy) string {
	if c.Version != nil {
		return c.Path + " (" + c.Version.String() + ")"
	}
	return c.Path
}

// wrapLines wraps text to w cells, at most n lines, the last one cut.
func wrapLines(st lipgloss.Style, text string, w, n int) []string {
	lines := strings.Split(lipgloss.Wrap(text, max(1, w), " /:"), "\n")
	if len(lines) > n {
		lines = lines[:n]
		lines[n-1] = truncate(strings.TrimRight(lines[n-1], " ")+" ...", w)
	}
	for i, l := range lines {
		lines[i] = st.Render(strings.TrimRight(l, " "))
	}
	return lines
}

// paneLines is the details pane: a line of padding each side, h lines.
func paneLines(lines []string, w, h int) []string {
	out := make([]string, 0, h)
	for _, l := range lines {
		if len(out) == h {
			break
		}
		out = append(out, " "+fit(l, max(0, w-2))+" ")
	}
	for len(out) < h {
		out = append(out, strings.Repeat(" ", w))
	}
	return out
}

// boxLines draws lines in a rounded box w wide and at most h high, with a
// title in the top border.
func (m Model) boxLines(title string, lines []string, w, h int) []string {
	s := m.sty
	bc := s.accent
	inner := max(1, w-4)
	var top string
	if title != "" {
		t := truncate(title, max(1, w-6))
		top = bc.Render("╭─") + " " + s.accentBold.Render(t) + " " + bc.Render(strings.Repeat("─", max(0, w-5-lipgloss.Width(t)))+"╮")
	} else {
		top = bc.Render("╭" + strings.Repeat("─", max(0, w-2)) + "╮")
	}
	out := []string{top}
	for _, l := range lines {
		if len(out) >= h-1 {
			break
		}
		out = append(out, bc.Render("│")+" "+fit(l, inner)+" "+bc.Render("│"))
	}
	return append(out, bc.Render("╰"+strings.Repeat("─", max(0, w-2))+"╯"))
}

// updateDetails handles keys while the details overlay is open: the
// cursor still moves and the overlay follows it.
func (m Model) updateDetails(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc", "i", "q", "enter":
		m.mode = modeBrowse
	case "o":
		return m.openSelected()
	case "c":
		return m.copySelected()
	case "down", "j":
		m.move(1)
	case "up", "k":
		m.move(-1)
	case "home", "g":
		m.move(-1 << 30)
	case "end", "G":
		m.move(1 << 30)
	}
	m.scroll()
	return m, nil
}
