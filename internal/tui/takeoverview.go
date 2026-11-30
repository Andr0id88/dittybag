package tui

import (
	"context"
	"errors"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// takeoverView is the screen showing `kgear takeover`'s commands. It
// only shows and copies them: kgear never runs them.
type takeoverView struct {
	back     mode // where esc returns
	loading  bool
	text     string // annotated display
	commands string // runnable commands only
	complete bool
	err      error
	offset   int
	seq      int
	cancel   context.CancelFunc // stops the owner probes of the open screen
}

// stop cancels the owner probes still running.
func (v *takeoverView) stop() {
	if v.cancel != nil {
		v.cancel()
		v.cancel = nil
	}
}

// takeoverMsg is the outcome of the owner probes.
type takeoverMsg struct {
	seq      int
	text     string
	commands string
	complete bool
	err      error
}

// errNoBlock is a plan that came back empty: an error, never an empty block.
var errNoBlock = errors.New("takeover produced no commands")

// openTakeover opens the takeover screen and probes the owners of the old
// copies in the background.
func (m Model) openTakeover(back mode) (tea.Model, tea.Cmd) {
	tp, ctx := m.d.TakeoverPlan, m.ctx
	if tp == nil {
		m.setStatus("run kgear takeover after quitting to see the commands", toneDim)
		return m, nil
	}
	m.tk.stop() // never two probes at once
	ctx, cancel := context.WithCancel(ctx)
	m.tk = takeoverView{back: back, loading: true, seq: m.tk.seq + 1, cancel: cancel}
	m.mode = modeTakeover
	m.status = ""
	seq := m.tk.seq
	return m, tea.Batch(m.spin.Tick, func() tea.Msg {
		block, err := tp(ctx)
		return takeoverMsg{seq: seq, text: block.Text, commands: block.Commands, complete: block.Complete, err: err}
	})
}

func (m Model) gotTakeover(msg takeoverMsg) (tea.Model, tea.Cmd) {
	if msg.seq != m.tk.seq {
		return m, nil
	}
	m.tk.stop() // release the context
	m.tk.loading = false
	m.tk.text, m.tk.commands, m.tk.err = msg.text, msg.commands, msg.err
	if msg.err == nil && strings.TrimSpace(msg.text) == "" {
		m.tk.err = errNoBlock
	}
	m.tk.complete = m.tk.err == nil && msg.complete
	if m.tk.err != nil {
		m.tk.text, m.tk.commands = "", ""
	}
	if m.tk.complete {
		m.run.takeover = hint{}
		m.tkHint, m.tkHintKnown = hint{}, true
		m.tkHintSeq++
		return m.runDoctor(false)
	}
	return m, nil
}

// updateTakeover scrolls, copies or leaves the takeover screen.
func (m Model) updateTakeover(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	n := len(m.takeoverLines())
	h := m.pageHeight()
	switch k := msg.String(); k {
	case "esc", "q", "backspace":
		m.tk.stop()
		m.tk.loading = false
		m.mode = m.tk.back
		m.status = ""
	case "r":
		return m.openTakeover(m.tk.back)
	case "c":
		if m.tk.commands == "" {
			return m, nil
		}
		m.setStatus("commands copied; review, then paste in a shell", toneAccent)
		return m, tea.SetClipboard(m.tk.commands)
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
// the reminder that kgear runs nothing, then the block. Long commands
// wrap on screen only; c copies them as printed.
func (m Model) takeoverLines() []string {
	s := m.sty
	w := m.inner().w
	out := []string{"  " + s.bold.Render("Finish handover to kgear"), ""}
	switch {
	case m.tk.loading:
		return append(out, "  "+m.spin.View()+" "+s.dim.Render("checking who installed each copy..."))
	case m.tk.err != nil:
		out = append(out, "  "+s.err.Bold(true).Render("Could not work out the commands"))
		out = append(out, noteLinesN(s.err, oneLine(m.tk.err.Error()), w, 6)...)
		return append(out, "", "  "+s.dim.Render("kgear takeover prints the same after quitting; esc goes back"))
	}
	if m.tk.complete {
		return append(out, noteLinesN(s.ok, "Handover complete. "+strings.TrimSpace(m.tk.text), w, 4)...)
	}
	out = append(out, noteLinesN(s.dim, "Replacements are installed. kgear never runs these commands. Copy, review and run them in your shell, then press r to recheck.", w, 3)...)
	out = append(out, "")
	cw := max(10, w-4)
	for _, l := range strings.Split(strings.TrimRight(m.tk.text, "\n"), "\n") {
		switch {
		case l == "":
			out = append(out, "")
		case strings.HasPrefix(l, "#"):
			// A wrapped comment stays a comment, so a pasted selection is safe.
			for i, p := range strings.Split(lipgloss.Wrap(l, cw, " /"), "\n") {
				ind := "  "
				if i > 0 {
					ind = "  # "
				}
				out = append(out, ind+s.dim.Render(strings.TrimRight(p, " ")))
			}
		default:
			for _, p := range shellWrap(l, cw) {
				out = append(out, "  "+s.text.Render(p))
			}
		}
	}
	return out
}

// shellWrap wraps a command to w cells the way takeover.Render does:
// only at spaces outside quotes, every line but the last ending in " \"
// and the next indented, so a selection copied off the screen is still
// the same command. A word longer than the line stays whole.
func shellWrap(line string, w int) []string {
	if lipgloss.Width(line) <= w {
		return []string{line}
	}
	var breaks []int // spaces outside quotes
	var quote byte
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case quote == '\'' && c == '\'':
			quote = 0
		case quote == '\'':
		case c == '\\' && i+1 < len(line):
			i++
		case quote == '"' && c == '"':
			quote = 0
		case quote == '"':
		case c == '\'' || c == '"':
			quote = c
		case c == ' ' && i > 0 && line[i-1] != ' ':
			breaks = append(breaks, i)
		}
	}
	const cont = "    "
	var out []string
	start, prefix := 0, ""
	for {
		rest := prefix + line[start:]
		if lipgloss.Width(rest) <= w {
			return append(out, rest)
		}
		// The last break that keeps the line and " \" within w, else the
		// first break after start.
		cut := -1
		for _, b := range breaks {
			if b <= start {
				continue
			}
			if cut >= 0 && lipgloss.Width(prefix+line[start:b])+2 > w {
				break
			}
			cut = b
		}
		if cut < 0 {
			return append(out, rest) // no space left to break at
		}
		out = append(out, prefix+line[start:cut]+" \\")
		start = cut + 1
		for start < len(line) && line[start] == ' ' {
			start++
		}
		prefix = cont
	}
}

// takeoverPage is the visible part of the takeover screen.
func (m Model) takeoverPage() []string {
	return m.pageAt(m.takeoverLines(), m.tk.offset)
}
