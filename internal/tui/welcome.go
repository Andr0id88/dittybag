package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// The first-run welcome: a card in the middle of the frame, shown at once
// (the machine is observed behind it) only when there was no config. Any
// key or click continues to the CLIs tab; q quits.

// tagline is kgear's pitch in one line.
const tagline = "Your Kubernetes gear: install, pin, switch and keep current, from one TUI."

// welcomeMaxW is the welcome card's widest.
const welcomeMaxW = 80

// leaveWelcome closes the welcome on the CLIs tab, where the ticked
// selection is reviewed.
func (m Model) leaveWelcome() (tea.Model, tea.Cmd) {
	m.mode, m.tab = modeBrowse, tabCLIs
	m.scroll()
	save := m.d.SaveWelcomeSeen
	if save == nil {
		return m, nil
	}
	return m, func() tea.Msg { return welcomeSavedMsg{err: save()} }
}

// welcomeSavedMsg is the outcome of recording that the welcome was seen.
type welcomeSavedMsg struct{ err error }

// gotWelcomeSaved notes a failed record; the welcome may then show again.
func (m Model) gotWelcomeSaved(msg welcomeSavedMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		m.setStatus("ui.yaml not written, the welcome may show again: "+oneLine(msg.err.Error()), toneWarn)
	}
	return m, nil
}

// welcomeShape is one way of fitting the welcome: with a border or not,
// blank lines between the blocks or not, the key hints or not, what was
// found under a title or on one line, the name above the tagline or only
// in the header.
type welcomeShape struct{ border, gaps, keys, foundTitle, name bool }

var welcomeShapes = []welcomeShape{
	{true, true, true, true, true}, {true, false, true, true, true}, {false, false, true, true, true},
	{false, false, false, true, true}, {false, false, false, false, true}, {false, false, false, false, false},
}

// welcomeLines is the welcome centred in w by h: the first shape that
// fits, else the last one cut, always ending in the way out.
func (m Model) welcomeLines(w, h int) []string {
	var lines []string
	cw := min(welcomeMaxW, w)
	for _, sh := range welcomeShapes {
		lines = m.welcomeCard(sh, cw)
		if len(lines) <= h {
			break
		}
	}
	if len(lines) > h {
		cont := lines[len(lines)-1]
		lines = append(lines[:max(0, h-1)], cont)
	}
	out := make([]string, max(0, (h-len(lines))/2))
	left := strings.Repeat(" ", max(0, (w-cw)/2))
	for _, l := range lines {
		out = append(out, left+l)
	}
	return out
}

// welcomeCard is the welcome in shape sh, w cells wide.
func (m Model) welcomeCard(sh welcomeShape, w int) []string {
	s := m.sty
	iw := max(10, w-2)
	if sh.border {
		iw = max(10, w-4)
	}
	center := func(styled string) string {
		return strings.Repeat(" ", max(0, (iw-lipgloss.Width(styled))/2)) + styled
	}
	// wrapped is text wrapped to iw after a lead, later lines indented as
	// far as the lead.
	wrapped := func(st lipgloss.Style, lead, text string) []string {
		ind := strings.Repeat(" ", lipgloss.Width(lead))
		var out []string
		for i, l := range strings.Split(lipgloss.Wrap(text, max(1, iw-len(ind)), " "), "\n") {
			p := ind
			if i == 0 {
				p = lead
			}
			out = append(out, p+st.Render(strings.TrimRight(l, " ")))
		}
		return out
	}
	var head []string
	if sh.name {
		head = append(head, center(s.brand.Render("kgear")))
	}
	// Too long for one line: broken after the colon, so the halves read
	// as a title and what it means.
	tag := []string{tagline}
	if lipgloss.Width(tagline) > iw {
		a, b, _ := strings.Cut(tagline, ": ")
		tag = []string{a + ":", b}
	}
	for _, t := range tag {
		for _, l := range strings.Split(lipgloss.Wrap(t, iw, " "), "\n") {
			head = append(head, center(s.text.Render(strings.TrimRight(l, " "))))
		}
	}
	found := adoptedSummary(m.d.Adopted)
	if found == "" {
		found = "nothing yet, a starter set is ticked"
	}
	foundBlock := append([]string{s.section.Render("Found on this machine")}, wrapped(s.text, "  ", found)...)
	if !sh.foundTitle {
		foundBlock = wrapped(s.text, s.section.Render("Found:")+" ", found)
	}
	var next []string
	for _, l := range []string{
		"1. Review what is ticked.",
		"2. Press s to apply; nothing changes until you confirm.",
		"3. Old copies stay untouched; kgear shows you how to remove them.",
	} {
		num, rest, _ := strings.Cut(l, " ")
		next = append(next, wrapped(s.text, s.accentBold.Render(num)+" ", rest)...)
	}
	blocks := [][]string{head, foundBlock, next}
	if sh.keys {
		// What the keys do on the CLIs tab; on the welcome any key continues.
		var parts []string
		for _, k := range [][2]string{{"space", "tick"}, {"enter", "versions"}, {"?", "help"}} {
			parts = append(parts, s.keyBadge(k[0], false)+" "+s.dim.Render(k[1]))
		}
		keys := strings.Join(parts, "   ")
		if lipgloss.Width(keys) <= iw {
			blocks = append(blocks, []string{center(s.dim.Render("On the next screen:")), center(keys)})
		}
	}
	blocks = append(blocks, []string{center(s.accentBold.Render("press any key to continue"))})
	var body []string
	for i, b := range blocks {
		if i > 0 && sh.gaps {
			body = append(body, "")
		}
		body = append(body, b...)
	}
	if !sh.border {
		for i, l := range body {
			body[i] = " " + fit(l, iw) + " "
		}
		return body
	}
	r := s.rule
	out := []string{r.Render("╭" + strings.Repeat("─", w-2) + "╮")}
	for _, l := range body {
		out = append(out, r.Render("│")+" "+fit(l, iw)+" "+r.Render("│"))
	}
	return append(out, r.Render("╰"+strings.Repeat("─", w-2)+"╯"))
}
