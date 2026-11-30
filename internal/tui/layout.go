package tui

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// Window sizes where the screen changes shape.
const (
	framedMinWidth  = 70  // narrower: no panel border, a plain rule instead
	framedMinHeight = 16  // shorter: likewise
	detailsMinWidth = 110 // narrower: the details pane is an overlay on i
)

// maxFrameWidth caps the frame on wide terminals. Past it the frame keeps
// this width and is centred, so the table and the details pane stay side
// by side instead of drifting to opposite edges with empty space between.
const maxFrameWidth = 150

// rect is a screen area in cells; x is relative to the frame's left edge
// (layout.x on screen) and y is absolute.
type rect struct{ x, y, w, h int }

// layout is the geometry of one render, computed once from the window size,
// mode and tab. The view draws from it and mouse hit-testing reads it.
type layout struct {
	// x is the frame's left margin on screen: 0 up to maxFrameWidth
	// columns, else half the columns the frame does not use. width is the
	// frame's width.
	x             int
	width, height int
	framed        bool // rounded panel around the body
	body          rect // between the tab line and the bottom rule
	list          rect // the table (left part of body)
	details       rect // the details pane; w == 0 when hidden
	overlay       rect // a box over the list; w == 0 when none
	banner        []string
	notes         []string
	titles        int  // 1 when the column titles line is drawn
	rows          rect // the visible window of list entries
	nameW         int
	colW          []int
	msgY, keysY   int
	// tabsY is the line of the tab labels; tabs are where each label is
	// drawn (fewer than numTabs when they do not all fit) and tabLabels
	// the labels themselves.
	tabsY     int
	tabs      []rect
	tabLabels []string
}

// frameX is the frame's left margin: the columns the capped frame leaves
// free, split evenly with any odd one on the right.
func (m Model) frameX() int {
	return max(0, (m.termWidth-max(1, m.width))/2)
}

// listMode reports whether the mode shows the tab's table.
func (m Model) listMode() bool {
	switch m.mode {
	case modeBrowse, modeFilter, modeAsk, modeAdd:
		return true
	case modePicker:
		return m.width >= detailsMinWidth // the picker takes the pane
	}
	return false
}

// wide reports whether the details pane fits beside the table.
func (m Model) wide() bool { return m.width >= detailsMinWidth }

// detailsWidth is the pane's width (without the separator) at window width w.
func detailsWidth(w int) int {
	if w >= 150 {
		return 44
	}
	return 36
}

// frame is the cheap part of the layout: whether there is a border and the
// body area. It needs no rows.
func (m Model) frame() (framed bool, body rect) {
	w, h := max(1, m.width), max(1, m.height)
	framed = w >= framedMinWidth && h >= framedMinHeight
	top := 3 // header, tabs, rule
	if framed {
		top = 2 // header, top border with the tabs
	}
	const bottom = 3 // bottom rule, message, keys
	body = rect{x: 0, y: top, w: w, h: max(1, h-top-bottom)}
	if framed {
		body.x, body.w = 1, w-2
	}
	return framed, body
}

// padX is the inner padding left and right of the content inside the
// panel border; without a border there is none.
func padX(framed bool) int {
	if framed {
		return 1
	}
	return 0
}

// inner is the content area of the body: the body less the padding.
func (m Model) inner() rect {
	framed, body := m.frame()
	p := padX(framed)
	return rect{x: body.x + p, y: body.y, w: max(1, body.w-2*p), h: body.h}
}

// layout computes the geometry of the current screen.
func (m Model) layout() layout {
	l := layout{x: m.frameX(), width: max(1, m.width), height: max(1, m.height)}
	l.framed, l.body = m.frame()
	l.msgY, l.keysY = l.height-2, l.height-1
	l.list = m.inner()
	if m.listMode() && m.wide() && m.tab != tabHome { // Home takes the full width
		dw := detailsWidth(l.width)
		sep := l.body.x + l.body.w - dw - 1
		l.list.w = max(1, sep-padX(l.framed)-l.list.x)
		l.details = rect{x: sep + 1, y: l.body.y, w: dw, h: l.body.h}
	}
	l.tabsY = 1
	l.tabLabels, l.tabs = m.tabSpans(l)
	if !m.listMode() {
		return l
	}
	if m.tab == tabHome {
		// The steps are Home's rows, for mouse hit-testing.
		g := m.homeGeometry(l.list.w, l.list.h, len(m.homeSteps()))
		l.rows = rect{x: l.list.x, y: l.list.y + g.stepsY, w: l.list.w, h: g.shown}
		return l
	}
	rows := m.visibleRows()
	l.banner = m.bannerLines(l.list.w)
	l.notes = m.notes(m.tab, rows, l.list.w)
	if len(rows) > 0 {
		l.titles = 1
		l.nameW, l.colW = columns(m.tab, rows, l.list.w)
	}
	y := l.list.y + len(l.banner) + len(l.notes) + l.titles
	l.rows = rect{x: l.list.x, y: y, w: l.list.w, h: max(1, l.list.y+l.list.h-y)}
	if m.mode == modeAdd {
		l.overlay = m.overlayRect(l, min(m.dialogWidth(), l.list.w))
	}
	return l
}

// overlayRect centres a box of width w over the list, one line below its
// top when there is room.
func (m Model) overlayRect(l layout, w int) rect {
	w = max(10, min(w, l.list.w))
	r := rect{x: l.list.x + (l.list.w-w)/2, y: l.list.y, w: w, h: l.list.h}
	if l.list.h >= 14 {
		r.y, r.h = r.y+1, r.h-2
	}
	return r
}

// entry is one line of the table: a section header (row < 0), the blank
// line before one (gap), or a row.
type entry struct {
	section int
	row     int // index into the visible rows
	gap     bool
}

// sectionGapMinBody is the body height from which a blank line separates
// the sections; shorter bodies keep every line for rows (80x24 included).
const sectionGapMinBody = 20

// sectionTitles are the group headers of each tab, by row section. A tab
// without titles is one plain list.
var sectionTitles = [numTabs][]string{
	tabCLIs: {"MANAGED", "ON THIS SYSTEM", "AVAILABLE"},
	tabKrew: {"INSTALLED", "AVAILABLE"},
	// The cron row has no header.
	tabHealth: {secCron: "", secAttention: "NEEDS ATTENTION", secPassing: "PASSING", secPending: "NOT CHECKED"},
}

func sectionTitle(tab, sec int) string {
	if sec < 0 || sec >= len(sectionTitles[tab]) {
		return ""
	}
	return sectionTitles[tab][sec]
}

// entries are the current tab's table lines for rows; see tableEntries.
func (m Model) entries(rows []row) []entry {
	return tableEntries(m.tab, rows, m.bodyHeight() >= sectionGapMinBody)
}

// tableEntries interleaves section headers with the rows (already ordered
// by section), with a blank line before every header but the first when
// gaps is set. Empty sections have no header.
func tableEntries(tab int, rows []row, gaps bool) []entry {
	out := make([]entry, 0, len(rows)+6)
	prev := -1
	for i, r := range rows {
		if r.section != prev && sectionTitle(tab, r.section) != "" {
			if gaps && len(out) > 0 {
				out = append(out, entry{section: r.section, row: -1, gap: true})
			}
			out = append(out, entry{section: r.section, row: -1})
		}
		prev = r.section
		out = append(out, entry{section: r.section, row: i})
	}
	return out
}

// entryIndex is the line of row c among the entries (0 when absent).
func entryIndex(ents []entry, c int) int {
	for i, e := range ents {
		if e.row == c {
			return i
		}
	}
	return 0
}

// cursorLine is the cursor's line among the current tab's entries.
func (m Model) cursorLine() int {
	return entryIndex(m.entries(m.visibleRows()), m.cursor[m.tab])
}

// window is the visible slice of entries: the offset clamped to them.
func window(ents []entry, off, h int) (from, to int) {
	from = max(0, min(off, len(ents)-h))
	return from, min(len(ents), from+h)
}

// fit cuts s (which may carry colour) to w cells and pads it to exactly w.
func fit(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if lipgloss.Width(s) > w {
		s = ansi.Truncate(s, w, "")
	}
	if n := w - lipgloss.Width(s); n > 0 {
		s += strings.Repeat(" ", n)
	}
	return s
}

// splice draws over on top of base starting at column x; base keeps what
// is left and right of it.
func splice(base, over string, x int) string {
	ow := lipgloss.Width(over)
	left := fit(ansi.Truncate(base, x, ""), x)
	right := ""
	if lipgloss.Width(base) > x+ow {
		right = ansi.TruncateLeft(base, x+ow, "")
	}
	return left + "\x1b[m" + over + "\x1b[m" + right
}
