package tui

import (
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/Andr0id88/dittybag/internal/config"
	"github.com/Andr0id88/dittybag/internal/plan"
	"github.com/Andr0id88/dittybag/internal/version"
)

// picker chooses an exact version of one CLI to pin.
type picker struct {
	tool      string
	installed []version.V
	active    *version.V
	avail     []version.V
	loading   bool
	err       error
	showPre   bool
	cursor    int
	offset    int
}

// pickItem is one version in the picker.
type pickItem struct {
	v                 version.V
	installed, active bool
}

// versionsMsg carries releases fetched for the picker.
type versionsMsg struct {
	tool string
	vs   []version.V
	err  error
}

// items lists the installed versions, newest first, then the other
// releases newest first. Prereleases that are not installed are hidden
// unless showPre.
func (p picker) items() []pickItem {
	var out []pickItem
	inst := slices.Clone(p.installed)
	version.Sort(inst)
	for _, v := range inst {
		out = append(out, pickItem{v: v, installed: true, active: p.active != nil && *p.active == v})
	}
	av := slices.Clone(p.avail)
	version.Sort(av)
	for _, v := range av {
		if slices.Contains(p.installed, v) || (v.IsPre() && !p.showPre) {
			continue
		}
		out = append(out, pickItem{v: v})
	}
	return out
}

// hiddenPre counts the prereleases ctrl+p would show.
func (p picker) hiddenPre() int {
	n := 0
	for _, v := range p.avail {
		if v.IsPre() && !slices.Contains(p.installed, v) {
			n++
		}
	}
	return n
}

// find returns the index of v in items, or -1.
func (p picker) find(v version.V) int {
	for i, it := range p.items() {
		if it.v == v {
			return i
		}
	}
	return -1
}

// openPicker opens the version picker for the CLI under the cursor. When no
// releases are known (a pinned CLI is never looked up) they are fetched.
func (m Model) openPicker() (tea.Model, tea.Cmd) {
	r, ok := m.currentRow()
	if !ok || r.key.kind != kindCLI {
		return m, nil
	}
	var cs plan.CLIState
	if m.st != nil {
		cs = m.st.CLIs[r.name]
	}
	p := picker{tool: r.name, installed: cs.Installed, active: cs.Active, avail: cs.Available}
	if len(p.avail) == 0 {
		p.avail = m.versions[r.name]
	}
	var cmd tea.Cmd
	switch {
	case len(p.avail) > 0:
	case m.d.Versions != nil:
		p.loading = true
		fetch, ctx, tool := m.d.Versions, m.ctx, r.name
		cmd = tea.Batch(m.spin.Tick, func() tea.Msg {
			vs, err := fetch(ctx, tool)
			return versionsMsg{tool: tool, vs: vs, err: err}
		})
	case cs.Err != nil:
		p.err = cs.Err
	}
	m.pick = p
	m.mode = modePicker
	m.pickFocus()
	return m, cmd
}

// pickFocus puts the cursor on the pinned version, else the active one.
func (m *Model) pickFocus() {
	p := &m.pick
	p.cursor = 0
	if pol, ok := m.draft.CLIs[p.tool]; ok && pol.Kind == config.Pin {
		if i := p.find(pol.Pin); i >= 0 {
			p.cursor = i
			m.pickScroll()
			return
		}
	}
	if p.active != nil {
		if i := p.find(*p.active); i >= 0 {
			p.cursor = i
		}
	}
	m.pickScroll()
}

// pickListHeight is the number of versions that fit beside the title, the
// loading or error line and the hint.
func (m Model) pickListHeight() int {
	return max(1, m.bodyHeight()-4-len(m.pickStatusLines()))
}

// pickStatusLines is the loading, error or empty line under the list.
func (m Model) pickStatusLines() []string {
	s, p := m.sty, m.pick
	switch {
	case p.loading:
		return []string{"    " + m.spin.View() + " " + s.dim.Render("loading versions...")}
	case p.err != nil:
		return m.note(s.err, "could not load releases: "+oneLine(p.err.Error()))
	case len(p.items()) == 0:
		return []string{"    " + s.dim.Render("no releases found")}
	}
	return nil
}

func (m *Model) pickScroll() {
	p := &m.pick
	n := len(p.items())
	p.cursor = max(0, min(n-1, p.cursor))
	h := m.pickListHeight()
	if p.cursor < p.offset {
		p.offset = p.cursor
	}
	if p.cursor >= p.offset+h {
		p.offset = p.cursor - h + 1
	}
	p.offset = max(0, min(p.offset, n-h))
}

func (m Model) updatePicker(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	p := &m.pick
	switch msg.String() {
	case "esc", "q":
		m.mode = modeBrowse
		return m, nil
	case "down", "j":
		p.cursor++
	case "up", "k":
		p.cursor--
	case "pgdown", "ctrl+d":
		p.cursor += max(1, m.pickListHeight()-1)
	case "pgup", "ctrl+u":
		p.cursor -= max(1, m.pickListHeight()-1)
	case "home", "g":
		p.cursor = 0
	case "end", "G":
		p.cursor = 1 << 30
	case "ctrl+p":
		items := p.items()
		var cur *version.V
		if p.cursor < len(items) {
			cur = &items[p.cursor].v
		}
		p.showPre = !p.showPre
		if cur != nil {
			p.cursor = max(0, p.find(*cur))
		}
	case "enter":
		items := p.items()
		if p.loading || p.cursor >= len(items) {
			return m, nil
		}
		return m.pin(p.tool, items[p.cursor].v), nil
	}
	m.pickScroll()
	return m, nil
}

// pin ticks the CLI if needed and pins it to v.
func (m Model) pin(tool string, v version.V) Model {
	if _, ok := m.draft.CLIs[tool]; !ok {
		m.tick(itemKey{kindCLI, tool})
		m.justTicked = nil // a pin needs no release lookup
	}
	m.draft.CLIs[tool] = config.Policy{Kind: config.Pin, Pin: v}
	m.setStatus(fmt.Sprintf("%s pinned to %s", tool, v), toneAccent)
	m.mode = modeBrowse
	return m
}

func (m Model) gotVersions(msg versionsMsg) (tea.Model, tea.Cmd) {
	if msg.err == nil {
		m.versions[msg.tool] = msg.vs
	}
	if m.mode != modePicker || m.pick.tool != msg.tool || !m.pick.loading {
		return m, nil
	}
	m.pick.loading = false
	m.pick.avail, m.pick.err = msg.vs, msg.err
	m.pickFocus()
	return m, nil
}

// pickerLines draws the picker.
func (m Model) pickerLines() []string {
	s := m.sty
	p := m.pick
	title := "  " + s.bold.Render("Pick a version of "+p.tool)
	if pol, ok := m.draft.CLIs[p.tool]; ok {
		title += s.dim.Render("  now " + policyLabel(pol))
	}
	out := []string{title, ""}
	items := p.items()
	h := m.pickListHeight()
	var pinned *version.V
	if pol, ok := m.draft.CLIs[p.tool]; ok && pol.Kind == config.Pin {
		pinned = &pol.Pin
	}
	vw := 0
	for _, it := range items {
		vw = max(vw, len(it.v.String()))
	}
	for i := p.offset; i < len(items) && i < p.offset+h; i++ {
		it := items[i]
		var labels []string
		if it.installed {
			labels = append(labels, "installed")
		}
		if it.active {
			labels = append(labels, "active")
		}
		if pinned != nil && *pinned == it.v {
			labels = append(labels, "pinned")
		}
		if it.v.IsPre() {
			labels = append(labels, "(prerelease)")
		}
		bar, ver := "  ", s.text.Render(pad(it.v.String(), vw))
		if i == p.cursor {
			bar, ver = s.cursorBar.Render("▌")+" ", s.bold.Render(pad(it.v.String(), vw))
		}
		line := "  " + bar + ver
		if len(labels) > 0 {
			line += "  " + s.dim.Render(strings.Join(labels, ", "))
		}
		out = append(out, line)
	}
	out = append(out, m.pickStatusLines()...)
	out = append(out, "")
	hint := "enter pin · j/k move · esc cancel"
	if n := p.hiddenPre(); n > 0 && !p.showPre {
		hint = fmt.Sprintf("enter pin · ctrl+p show %d prereleases · esc cancel", n)
	} else if p.showPre && n > 0 {
		hint = "enter pin · ctrl+p hide prereleases · esc cancel"
	}
	out = append(out, "  "+s.faint.Render(hint))
	return out
}
