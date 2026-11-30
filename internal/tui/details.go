package tui

import (
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/Andr0id88/dittybag/internal/config"
	"github.com/Andr0id88/dittybag/internal/plan"
	"github.com/Andr0id88/dittybag/internal/version"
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
	return out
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
	status(r.cells[2])
	managed := cs.Active != nil || len(cs.Installed) > 0
	if cs.Active != nil {
		field("active", s.text, cs.Active.String())
	} else if managed {
		field("active", s.warn, "none")
	}
	var others []string
	vs := slices.Clone(cs.Installed)
	version.Sort(vs)
	for _, v := range vs {
		if cs.Active == nil || v != *cs.Active {
			others = append(others, v.String())
		}
	}
	field("also have", s.dim, strings.Join(others, ", "))
	if ticked && m.st != nil && cs.Err == nil {
		if target, _, ok := pol.Resolve(cs.Available, cs.Current()); ok {
			switch {
			case cs.Active != nil && *cs.Active == target:
				field("on apply", s.dim, "no change")
			case slices.Contains(cs.Installed, target):
				field("on apply", s.accent, "switch to "+target.String())
			case cs.Active != nil && cs.Active.Less(target):
				field("on apply", s.accent, "update to "+target.String())
			default:
				field("on apply", s.accent, "install "+target.String())
			}
		}
	}
	if !ticked && m.removing(r.key) {
		field("on apply", s.err, "remove every managed version")
	}
	if cs.Active != nil && m.d.BinDir != "" {
		field("path", s.text, strings.TrimRight(m.d.BinDir, "/")+"/"+r.name)
	}
	if cs.System != nil {
		head := "on this system:"
		if managed || ticked {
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
