package tui

import (
	"errors"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// takeoverView is the screen showing `dittybag takeover`'s commands. It
// only shows and copies them: dittybag never runs them.
type takeoverView struct {
	back    mode // where esc returns
	loading bool
	text    string // the takeover.Render block
	err     error
	offset  int
	seq     int
}

// takeoverMsg is the outcome of the owner probes.
type takeoverMsg struct {
	seq  int
	text string
	err  error
}

// errNoBlock is a plan that came back empty: an error, never an empty block.
var errNoBlock = errors.New("takeover produced no commands")

// openTakeover opens the takeover screen and probes the owners of the old
// copies in the background.
func (m Model) openTakeover(back mode) (tea.Model, tea.Cmd) {
	tp, ctx := m.d.TakeoverPlan, m.ctx
	if tp == nil {
		m.setStatus("run dittybag takeover after quitting to see the commands", toneDim)
		return m, nil
	}
	m.tk = takeoverView{back: back, loading: true, seq: m.tk.seq + 1}
	m.mode = modeTakeover
	m.status = ""
	seq := m.tk.seq
	return m, tea.Batch(m.spin.Tick, func() tea.Msg {
		text, err := tp(ctx)
		return takeoverMsg{seq: seq, text: text, err: err}
	})
}

func (m Model) gotTakeover(msg takeoverMsg) (tea.Model, tea.Cmd) {
	if msg.seq != m.tk.seq {
		return m, nil
	}
	m.tk.loading = false
	m.tk.text, m.tk.err = msg.text, msg.err
	if msg.err == nil && strings.TrimSpace(msg.text) == "" {
		m.tk.err = errNoBlock
	}
	if m.tk.err != nil {
		m.tk.text = ""
	}
	return m, nil
}

// updateTakeover scrolls, copies or leaves the takeover screen.
func (m Model) updateTakeover(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	n := len(m.takeoverLines())
	h := m.bodyHeight()
	switch k := msg.String(); k {
	case "esc", "q", "backspace":
		m.mode = m.tk.back
		m.status = ""
	case "c":
		if m.tk.text == "" {
			return m, nil
		}
		lines := strings.Count(strings.TrimRight(m.tk.text, "\n"), "\n") + 1
		m.setStatus(fmt.Sprintf("copied %s; paste them in a shell", count(lines, "line", "lines")), toneAccent)
		return m, tea.SetClipboard(m.tk.text)
	case "home", "g":
		m.tk.offset = 0
	case "end", "G":
		m.tk.offset = max(0, n-h)
	default:
		step := map[string]int{"down": 1, "j": 1, "up": -1, "k": -1,
			"pgdown": max(1, h-1), "ctrl+d": max(1, h-1), "pgup": -max(1, h-1), "ctrl+u": -max(1, h-1)}[k]
		m.tk.offset = max(0, min(m.tk.offset+step, n-h))
	}
	return m, nil
}

// takeoverLines is the whole takeover screen, before scrolling: a title,
// the reminder that dittybag runs nothing, then the block. Long commands
// wrap on screen only; c copies them as printed.
func (m Model) takeoverLines() []string {
	s := m.sty
	_, body := m.frame()
	w := body.w
	out := []string{"  " + s.bold.Render("Remove the old copies"), ""}
	switch {
	case m.tk.loading:
		return append(out, "  "+m.spin.View()+" "+s.dim.Render("checking who installed each copy..."))
	case m.tk.err != nil:
		out = append(out, "  "+s.err.Bold(true).Render("Could not work out the commands"))
		out = append(out, noteLinesN(s.err, oneLine(m.tk.err.Error()), w, 6)...)
		return append(out, "", "  "+s.dim.Render("dittybag takeover prints the same after quitting; esc goes back"))
	}
	out = append(out, noteLinesN(s.dim, "dittybag never runs these. c copies them all; paste them in a shell.", w, 3)...)
	out = append(out, "")
	cw := max(10, w-4)
	for _, l := range strings.Split(strings.TrimRight(m.tk.text, "\n"), "\n") {
		st, cont := s.text, "    "
		if strings.HasPrefix(l, "#") {
			// A wrapped comment stays a comment, so a pasted selection is safe.
			st, cont = s.dim, "  # "
		}
		if l == "" {
			out = append(out, "")
			continue
		}
		for i, p := range strings.Split(lipgloss.Wrap(l, cw, " /"), "\n") {
			ind := "  "
			if i > 0 {
				ind = cont
			}
			out = append(out, ind+st.Render(strings.TrimRight(p, " ")))
		}
	}
	return out
}

// takeoverPage is the visible part of the takeover screen.
func (m Model) takeoverPage() []string {
	return m.pageAt(m.takeoverLines(), m.tk.offset)
}
