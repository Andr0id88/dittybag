package tui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/Andr0id88/kgear/internal/config"
	"github.com/Andr0id88/kgear/internal/plan"
	"github.com/Andr0id88/kgear/internal/version"
)

// picker chooses an exact version of one CLI to pin.
type picker struct {
	tool      string
	installed []version.V
	active    *version.V
	avail     []version.V
	released  map[version.V]time.Time // release dates, where known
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
	tool     string
	vs       []version.V
	released map[version.V]time.Time
	err      error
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

// marks names the picker's landmark releases: "latest" on the newest
// stable release, "newest 1.36" on the newest stable release of every
// other minor line the picker shows.
func (p picker) marks() map[version.V]string {
	out := map[version.V]string{}
	var latest *version.V
	for _, v := range append(slices.Clone(p.avail), p.installed...) {
		if !v.IsPre() && (latest == nil || latest.Less(v)) {
			latest = &v
		}
	}
	type line struct{ major, minor int }
	newest := map[line]version.V{}
	for _, it := range p.items() {
		v := it.v
		l := line{v.Major, v.Minor}
		if cur, ok := newest[l]; !v.IsPre() && (!ok || cur.Less(v)) {
			newest[l] = v
		}
	}
	for l, v := range newest {
		if latest != nil && l == (line{latest.Major, latest.Minor}) {
			continue
		}
		out[v] = fmt.Sprintf("newest %d.%d", l.major, l.minor)
	}
	if latest != nil {
		out[*latest] = "latest"
	}
	return out
}

// wholeLabels joins the labels that fit whole in room cells, from the
// first; when not even the first fits, it is cut.
func wholeLabels(labels []string, room int) string {
	out := ""
	for _, l := range labels {
		next := l
		if out != "" {
			next = out + ", " + l
		}
		if len(next) > room {
			break
		}
		out = next
	}
	if out == "" && len(labels) > 0 {
		return truncate(labels[0], max(0, room))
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
	p := picker{tool: r.name, installed: cs.Installed, active: cs.Active, avail: cs.Available, released: cs.Released}
	if len(p.avail) == 0 {
		p.avail, p.released = m.versions[r.name], m.released[r.name]
	}
	var cmd tea.Cmd
	switch {
	case len(p.avail) > 0:
	case m.d.Versions != nil:
		p.loading = true
		fetch, dates, ctx, tool := m.d.Versions, m.d.Released, m.ctx, r.name
		cmd = tea.Batch(m.spin.Tick, func() tea.Msg {
			vs, err := fetch(ctx, tool)
			msg := versionsMsg{tool: tool, vs: vs, err: err}
			if err == nil && dates != nil {
				msg.released = dates(tool)
			}
			return msg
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

// pickArea is the picker's size: the details pane when it is shown, else
// the whole body.
func (m Model) pickArea() (w, h int) {
	body := m.inner()
	if m.wide() {
		dw := detailsWidth(max(1, m.width))
		return dw - 2, body.h
	}
	return body.w, body.h
}

// pickListHeight is the number of versions that fit under the title and
// above the loading or error line.
func (m Model) pickListHeight() int {
	w, h := m.pickArea()
	return max(1, h-3-len(m.pickStatusLines(w)))
}

// pickStatusLines is the loading, error or empty line under the list, w
// cells wide.
func (m Model) pickStatusLines(w int) []string {
	s, p := m.sty, m.pick
	switch {
	case p.loading:
		return []string{"  " + m.spin.View() + " " + s.dim.Render("loading versions...")}
	case p.err != nil:
		return noteLinesN(s.err, "could not load releases: "+oneLine(p.err.Error()), w, 6)
	case len(p.items()) == 0:
		return []string{"  " + s.dim.Render("no releases found")}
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
	before := m.snap()
	if _, ok := m.draft.CLIs[tool]; !ok {
		m.tick(itemKey{kindCLI, tool})
		m.justTicked = nil // a pin needs no release lookup
	}
	m.draft.CLIs[tool] = config.Policy{Kind: config.Pin, Pin: v}
	m.invalidate()
	m.record(before, fmt.Sprintf("pin %s %s", tool, v))
	m.setStatus(fmt.Sprintf("%s pinned to %s", tool, v), toneAccent)
	m.mode = modeBrowse
	return m
}

func (m Model) gotVersions(msg versionsMsg) (tea.Model, tea.Cmd) {
	if msg.err == nil {
		m.versions[msg.tool], m.released[msg.tool] = msg.vs, msg.released
	}
	if m.mode != modePicker || m.pick.tool != msg.tool || !m.pick.loading {
		return m, nil
	}
	m.pick.loading = false
	m.pick.avail, m.pick.released, m.pick.err = msg.vs, msg.released, msg.err
	m.pickFocus()
	return m, nil
}

// pickerLines draws the picker in w by h cells; its keys are on the key bar.
func (m Model) pickerLines(w, h int) []string {
	s := m.sty
	p := m.pick
	sub := ""
	if pol, ok := m.draft.CLIs[p.tool]; ok {
		sub = "now " + policyWords(pol)
	}
	out := []string{" " + s.bold.Render(truncate("Pick a version of "+p.tool, w-1)), " " + s.dim.Render(truncate(sub, w-1)), ""}
	items := p.items()
	lh := max(1, h-3-len(m.pickStatusLines(w)))
	var pinned *version.V
	if pol, ok := m.draft.CLIs[p.tool]; ok && pol.Kind == config.Pin {
		pinned = &pol.Pin
	}
	marks := p.marks()
	now := m.now()
	short := false
	vw, cw, aw := 0, 0, 0
	for _, it := range items {
		vw = max(vw, len(it.v.String()))
		cw = max(cw, len(channel(it.v)))
		aw = max(aw, len(releaseAge(now, p.released[it.v], false)))
	}
	// Too narrow for the labels beside the long ages: the short ones, and
	// single gaps between the columns.
	gap := "  "
	if w-(3+vw+2+cw+2+aw) < 16 {
		short, aw, gap = true, 0, " "
		for _, it := range items {
			aw = max(aw, len(releaseAge(now, p.released[it.v], true)))
		}
	}
	for i := p.offset; i < len(items) && i < p.offset+lh; i++ {
		it := items[i]
		// Most telling first: what is active or pinned, then the landmark
		// (latest, newest X.Y), then installed.
		var labels []string
		if it.active {
			labels = append(labels, "active")
		}
		if pinned != nil && *pinned == it.v {
			labels = append(labels, "pinned")
		}
		if mk := marks[it.v]; mk != "" {
			labels = append(labels, mk)
		}
		if it.installed {
			labels = append(labels, "installed")
		}
		sel := i == p.cursor
		ch, ver := channel(it.v), it.v.String()
		// Decide the row's shape before drawing it. The labels matter more
		// than the age: where they would not fit, the age shortens, then
		// gives way; then the version and channel stop padding to their
		// columns; and labels that still do not fit whole are left out
		// from the end.
		vPad, cPad := vw, cw
		lab := strings.Join(labels, ", ")
		width := func(ageW int, l string) int {
			n := 3 + vPad + len(gap) + cPad
			if ageW > 0 {
				n += len(gap) + ageW
			}
			if l != "" {
				n += len(gap) + len(l)
			}
			return n
		}
		age, ageW := releaseAge(now, p.released[it.v], short), aw
		if lab != "" && width(ageW, lab) > w {
			age = releaseAge(now, p.released[it.v], true)
			ageW = len(age)
			if age == "" || width(ageW, lab) > w {
				age, ageW = "", 0
				if width(0, lab) > w {
					vPad, cPad = len(ver), len(ch)
					lab = wholeLabels(labels, w-width(0, ""))
				}
			}
		}
		pt := &painter{sel: sel, sty: s}
		pt.add(s.text, " ")
		if sel {
			pt.bar(s.cursorBar)
			pt.add(s.bold, " "+pad(ver, vPad))
		} else {
			pt.add(s.text, "  "+pad(ver, vPad))
		}
		// Each piece is cut to what is left of the row, so the row never
		// runs past w.
		piece := func(st lipgloss.Style, text string, width int) {
			if room := w - pt.w; room > 0 && text != "" {
				pt.add(st, truncate(pad(text, width), room))
			}
		}
		piece(s.text, gap, len(gap))
		piece(s.tone(channelTone(ch)), ch, cPad)
		if ageW > 0 {
			piece(s.text, gap, len(gap))
			piece(s.dim, age, ageW)
		}
		if lab != "" {
			piece(s.text, gap, len(gap))
			piece(s.dim, lab, 0)
		}
		if sel {
			out = append(out, pt.line(w))
		} else {
			out = append(out, strings.TrimRight(pt.b.String(), " "))
		}
	}
	return append(out, m.pickStatusLines(w)...)
}
