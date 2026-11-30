package tui

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/Andr0id88/kgear/internal/apply"
	"github.com/Andr0id88/kgear/internal/config"
	"github.com/Andr0id88/kgear/internal/plan"
	"github.com/Andr0id88/kgear/internal/version"
)

// shortPolicy is a policy as the u status line shows it: the pinned
// version, "3.19.x" or "latest".
func shortPolicy(p config.Policy) string {
	if p.Kind == config.Pin {
		return p.Pin.String()
	}
	return policyLabel(p)
}

// newestStable is the newest stable release of major in vs.
func newestStable(vs []version.V, major int) (version.V, bool) {
	var best version.V
	ok := false
	for _, v := range vs {
		if v.IsPre() || v.Major != major {
			continue
		}
		if !ok || best.Less(v) {
			best, ok = v, true
		}
	}
	return best, ok
}

// bumpResult is what u would do to one CLI.
type bumpResult struct {
	next      config.Policy
	changed   bool
	unchecked bool   // its releases were not looked up yet
	why       string // why nothing changes
}

// bump moves a CLI's policy as far as its major allows: a pin to the newest
// stable release of its major, a minor track to the newest minor of its
// major. Tracking latest already follows the major. It never crosses a
// major; that stays in the version picker.
func (m Model) bump(name string) bumpResult {
	pol, ticked := m.draft.CLIs[name]
	if !ticked {
		return bumpResult{next: pol, why: "tick " + name + " first"}
	}
	var cs plan.CLIState
	if m.st != nil {
		cs = m.st.CLIs[name]
	}
	avail := cs.Available
	if len(avail) == 0 && cs.AvailableErr != nil {
		return bumpResult{next: pol, unchecked: true, why: name + ": versions could not be checked"}
	}
	if len(avail) == 0 {
		return bumpResult{next: pol, unchecked: true, why: name + ": versions not checked yet"}
	}
	switch pol.Kind {
	case config.Pin:
		if v, ok := newestStable(avail, pol.Pin.Major); ok && pol.Pin.Less(v) {
			return bumpResult{next: config.Policy{Kind: config.Pin, Pin: v}, changed: true}
		}
		return bumpResult{next: pol, why: fmt.Sprintf("%s %s is already the newest in major %d", name, pol.Pin, pol.Pin.Major)}
	case config.TrackMinor:
		if v, ok := newestStable(avail, pol.Major); ok && v.Minor > pol.Minor {
			return bumpResult{next: config.Policy{Kind: config.TrackMinor, Major: pol.Major, Minor: v.Minor}, changed: true}
		}
		return bumpResult{next: pol, why: fmt.Sprintf("%s %s is already the newest minor in major %d", name, policyLabel(pol), pol.Major)}
	}
	return bumpResult{next: pol, why: name + " already tracks the latest release of its major; s applies it"}
}

// majorNote mentions a newer major release, which u leaves to the picker.
func (m Model) majorNote(name string, pol config.Policy) string {
	if m.st == nil {
		return ""
	}
	cur := pol.Pin.Major
	if pol.Kind == config.TrackMinor {
		cur = pol.Major
	}
	if pol.Kind == config.TrackLatest {
		return ""
	}
	var top *version.V
	for _, v := range m.st.CLIs[name].Available {
		if !v.IsPre() && v.Major > cur && (top == nil || top.Less(v)) {
			top = &v
		}
	}
	if top == nil {
		return ""
	}
	return fmt.Sprintf("; major %s is in the picker (enter)", top)
}

// bumpOne is u: update the selected CLI within its major. It only changes
// the draft; s installs.
func (m Model) bumpOne() (tea.Model, tea.Cmd) {
	r, ok := m.currentRow()
	if !ok || r.key.kind != kindCLI {
		return m, nil
	}
	b := m.bump(r.name)
	if !b.changed {
		m.setStatus(b.why, toneDim)
		return m, nil
	}
	before := m.snap()
	old := m.draft.CLIs[r.name]
	m.draft.CLIs[r.name] = b.next
	m.invalidate()
	m.record(before, "update "+r.name)
	m.setStatus(fmt.Sprintf("%s: %s -> %s%s", r.name, shortPolicy(old), shortPolicy(b.next), m.majorNote(r.name, b.next)), toneAccent)
	m.scroll()
	return m, nil
}

// bumpAll is U: u for every ticked CLI, with one undo step.
func (m Model) bumpAll() (tea.Model, tea.Cmd) {
	names := slices.Sorted(func(yield func(string) bool) {
		for n := range m.draft.CLIs {
			if !yield(n) {
				return
			}
		}
	})
	before := m.snap()
	var moved []string
	unchecked := 0
	for _, n := range names {
		b := m.bump(n)
		switch {
		case b.unchecked:
			unchecked++
		case b.changed:
			moved = append(moved, fmt.Sprintf("%s %s -> %s", n, shortPolicy(m.draft.CLIs[n]), shortPolicy(b.next)))
			m.draft.CLIs[n] = b.next
		}
	}
	var msg string
	if len(moved) == 0 {
		msg = "nothing to update within the current majors"
	} else {
		m.invalidate()
		m.record(before, "update all")
		msg = fmt.Sprintf("updated %s: %s", count(len(moved), "CLI", "CLIs"), strings.Join(moved, ", "))
	}
	if unchecked > 0 {
		msg += fmt.Sprintf("; %d not checked yet", unchecked)
	}
	tn := toneAccent
	if len(moved) == 0 {
		tn = toneDim
	}
	m.setStatus(msg, tn)
	m.scroll()
	return m, nil
}

// askTickAbove is how many rows A ticks without asking first.
const askTickAbove = 20

// tickAll is A: selectAll(true), after asking when it would tick more than
// askTickAbove rows.
func (m Model) tickAll() (tea.Model, tea.Cmd) {
	if m.tab == tabHealth {
		return m, nil
	}
	n := 0
	for _, r := range m.visibleRows() {
		if !r.ticked {
			n++
		}
	}
	if n > askTickAbove {
		m.askYN(fmt.Sprintf("Tick %d rows? [y/N]", n), "tick them",
			func(m Model) (tea.Model, tea.Cmd) { return m.selectAll(true) })
		return m, nil
	}
	return m.selectAll(true)
}

// selectAll is A (on) and N (off): tick or untick every row the tab shows,
// after its filter. Unticking installed rows marks them for removal as a
// single untick does; nothing is removed before s.
func (m Model) selectAll(on bool) (tea.Model, tea.Cmd) {
	if m.tab == tabHealth {
		return m, nil // checks are not ticked
	}
	before := m.snap()
	hold := m.holdCursor()
	n := 0
	var removals []itemKey
	warn := ""
	for _, r := range m.visibleRows() {
		switch {
		case on && !r.ticked:
			m.tick(r.key)
			n++
		case !on && r.ticked:
			m.status = ""
			m.untick(r.key)
			if m.status != "" {
				warn = m.status
			}
			if m.removing(r.key) {
				removals = append(removals, r.key)
			}
			n++
		}
	}
	hold()
	label := "tick all"
	if !on {
		label = "untick all"
	}
	m.record(before, label)
	switch {
	case n == 0 && on:
		m.setStatus("every row shown is already ticked", toneDim)
	case n == 0:
		m.setStatus("no row shown is ticked", toneDim)
	case on:
		m.setStatus(fmt.Sprintf("ticked %s; ctrl+z undoes", count(n, "row", "rows")), toneAccent)
	default:
		msg := "unticked " + count(n, "row", "rows")
		if len(removals) > 0 {
			msg += fmt.Sprintf(", %d marked for removal", len(removals))
		}
		msg += "; ctrl+z undoes"
		tn := toneAccent
		if warn != "" {
			msg += "; " + warn
			tn = toneWarn
		}
		m.setStatus(msg, tn)
	}
	m.scroll()
	return m.checkTicked()
}

// writtenMsg is the outcome of w.
type writtenMsg struct {
	cfg *config.Config
	err error
}

// write is w: save the selection without installing anything.
func (m Model) write() (tea.Model, tea.Cmd) {
	switch {
	case m.saving:
		m.setStatus("still saving", toneDim)
		return m, nil
	case !m.dirty():
		m.setStatus("nothing to save; the config already matches", toneDim)
		return m, nil
	}
	m.saving, m.savingSeq = true, m.undoSeq
	save, cfg := m.d.SaveConfig, cloneConfig(m.draft)
	return m, func() tea.Msg {
		if save == nil {
			return writtenMsg{cfg: cfg, err: errors.New("saving is not available")}
		}
		return writtenMsg{cfg: cfg, err: save(cfg)}
	}
}

// saveErrText says why SaveConfig wrote nothing.
func saveErrText(err error) string {
	switch {
	case errors.Is(err, ErrConfigChanged):
		return ErrConfigChanged.Error()
	case errors.Is(err, apply.ErrLocked):
		return "a sync is running, try again shortly"
	}
	return "could not save: " + oneLine(err.Error())
}

// gotWritten makes the saved selection the baseline. Removals of installed
// items stay pending: they are out of the config, but only s removes them.
func (m Model) gotWritten(msg writtenMsg) (tea.Model, tea.Cmd) {
	m.saving = false
	if msg.err != nil {
		tn := toneErr
		if errors.Is(msg.err, ErrConfigChanged) || errors.Is(msg.err, apply.ErrLocked) {
			tn = toneWarn // nothing is wrong with the selection
		}
		m.setStatus(saveErrText(msg.err), tn)
		return m, nil
	}
	m.saved = cloneConfig(msg.cfg)
	m.d.FirstRun = false
	m.forgetUntil(m.savingSeq) // changes made while saving stay undoable
	m.invalidate()
	m.scroll()
	r := m.Removals()
	n := len(r.CLIs) + len(r.KrewPlugins) + len(r.HelmRepos) + len(r.HelmPlugins)
	switch n {
	case 0:
		msg := "selection saved, nothing installed"
		if m.cron == cronOn {
			msg += "; the next sync installs it"
		}
		m.setStatus(msg, toneOK)
	case 1:
		m.setStatus("saved; 1 removal still needs s", toneWarn)
	default:
		m.setStatus(fmt.Sprintf("saved; %d removals still need s", n), toneWarn)
	}
	return m, nil
}

// wheelStep is how many rows one wheel notch moves.
const wheelStep = 3

// wheel scrolls whatever the screen shows.
func (m Model) wheel(msg tea.MouseWheelMsg) (tea.Model, tea.Cmd) {
	var d int
	switch msg.Button {
	case tea.MouseWheelDown:
		d = wheelStep
	case tea.MouseWheelUp:
		d = -wheelStep
	default:
		return m, nil
	}
	if m.mode == modeBrowse && m.tab == tabHome {
		// One step per notch: there are at most five.
		n := len(m.homeSteps())
		m.homeCursor = max(0, min(n-1, m.homeCursor+d/wheelStep))
		m.homeArmed = false
		return m, nil
	}
	switch m.mode {
	case modeBrowse, modeDetails:
		m.move(d)
		m.scroll()
	case modeHelp:
		l := m.layout()
		n := len(m.helpLines(l.list.w)) - m.pageHeight()
		m.helpOff = max(0, min(n, m.helpOff+d))
	case modePicker:
		m.pick.cursor += d
		m.pickScroll()
	case modeConfirm:
		m.scrollBy(d, len(m.confirmLines()))
	case modeCron:
		m.scrollBy(d, len(m.cronScreen()))
	case modeTakeover:
		m.tk.offset = max(0, min(m.tk.offset+d, len(m.takeoverLines())-m.pageHeight()))
	case modeResult:
		m.scrollBy(d, len(m.resultLines()))
	case modeApplying:
		m.scrollApplying(d)
	}
	return m, nil
}

// click handles a left click on the browse screen: a tab switches to it, a
// row selects it, and the row's marker toggles it. Positions come from the
// same layout the view draws.
func (m Model) click(msg tea.MouseClickMsg) (tea.Model, tea.Cmd) {
	if msg.Button != tea.MouseLeft {
		return m, nil
	}
	l := m.layout()
	// Hit-test in frame columns; the margins beside the frame do nothing.
	msg.X -= l.x
	if msg.X < 0 || msg.X >= l.width {
		return m, nil
	}
	if msg.Y == l.tabsY {
		m.homeArmed = false
		for i, t := range l.tabs {
			if msg.X >= t.x && msg.X < t.x+t.w {
				m.tab = i
				m.scroll()
				return m, nil
			}
		}
		return m, nil
	}
	if m.tab == tabHome {
		return m.homeClick(l, msg.X, msg.Y)
	}
	rs := l.rows
	if msg.X < rs.x || msg.X >= rs.x+rs.w || msg.Y < rs.y || msg.Y >= rs.y+rs.h {
		return m, nil
	}
	ents := m.entries(m.visibleRows())
	from, to := window(ents, m.offset[m.tab], rs.h)
	i := from + msg.Y - rs.y
	if i >= to || ents[i].row < 0 {
		return m, nil // below the last row, or a section header
	}
	m.cursor[m.tab] = ents[i].row
	if dx := msg.X - rs.x; dx >= markerX-1 && dx <= markerX+1 {
		before := m.snap()
		label := m.toggle()
		m.record(before, label)
		m.scroll()
		return m.checkTicked()
	}
	m.scroll()
	return m, nil
}

// markerX is the column of the tick marker within a row: after the cursor
// bar, the status glyph and a space. A click there, or on the space either
// side, toggles; a click on the glyph only selects.
const markerX = 3
