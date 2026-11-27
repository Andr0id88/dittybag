package tui

import (
	"context"
	"errors"
	"fmt"

	tea "charm.land/bubbletea/v2"

	"github.com/Andr0id88/dittybag/internal/apply"
	"github.com/Andr0id88/dittybag/internal/config"
	"github.com/Andr0id88/dittybag/internal/plan"
)

// Messages of the apply flow.
type (
	savedMsg struct {
		cfg *config.Config
		err error
	}
	progressMsg struct {
		a   plan.Action
		err error
	}
	applyDoneMsg struct {
		res apply.Result
		err error
	}
)

// run is the state of one confirm, save and apply pass.
type run struct {
	plan      plan.Plan
	offset    int // confirm and result scroll
	ch        chan tea.Msg
	cancel    context.CancelFunc
	cancelled bool
	lines     []progressMsg
	saveErr   error
	err       error // setup failure from Apply
	res       apply.Result
}

// startApply builds the plan and opens the confirm screen.
func (m Model) startApply() (tea.Model, tea.Cmd) {
	if m.st == nil || m.loading {
		m.setStatus("still checking versions, try again in a moment", toneWarn)
		return m, nil
	}
	p := plan.Build(m.draft, *m.st, plan.Apply, m.Removals())
	if len(p.Actions)+len(p.Errors) == 0 && !m.dirty() {
		m.setStatus("nothing to apply", toneDim)
		return m, nil
	}
	m.run = run{plan: p}
	m.mode = modeConfirm
	return m, nil
}

func (m Model) updateConfirm(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "y", "Y":
		m.mode = modeApplying
		save, cfg := m.d.SaveConfig, cloneConfig(m.draft)
		return m, func() tea.Msg {
			if save == nil {
				return savedMsg{cfg: cfg, err: errors.New("saving is not available")}
			}
			return savedMsg{cfg: cfg, err: save(cfg)}
		}
	case "down", "j", "up", "k", "pgdown", "pgup", "ctrl+d", "ctrl+u":
		m.scrollPage(msg.String(), len(m.confirmLines()))
		return m, nil
	}
	m.mode = modeBrowse
	return m, nil
}

// scrollPage moves the confirm or result screen by a line or a page.
func (m *Model) scrollPage(k string, n int) {
	h := m.bodyHeight()
	step := map[string]int{"down": 1, "j": 1, "up": -1, "k": -1}[k]
	switch k {
	case "pgdown", "ctrl+d":
		step = max(1, h-1)
	case "pgup", "ctrl+u":
		step = -max(1, h-1)
	}
	m.run.offset = max(0, min(m.run.offset+step, n-h))
}

// gotSaved runs the plan once the config is on disk: Apply resolves helm and
// krew from the saved config.
func (m Model) gotSaved(msg savedMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		m.run.saveErr = msg.err
		m.run.offset = 0
		m.mode = modeResult
		return m, nil
	}
	m.saved = cloneConfig(msg.cfg)
	m.d.FirstRun = false
	ctx, cancel := context.WithCancel(m.ctx)
	ch := make(chan tea.Msg, 16)
	m.run.ch, m.run.cancel = ch, cancel
	ap, p := m.d.Apply, m.run.plan
	return m, func() tea.Msg {
		go func() {
			defer cancel()
			if ap == nil {
				ch <- applyDoneMsg{err: errors.New("applying is not available")}
				return
			}
			res, err := ap(ctx, p, func(a plan.Action, err error) { ch <- progressMsg{a: a, err: err} })
			ch <- applyDoneMsg{res: res, err: err}
		}()
		return <-ch
	}
}

// waitRun waits for the next progress line or the end of the run.
func (m Model) waitRun() tea.Cmd {
	ch := m.run.ch
	return func() tea.Msg { return <-ch }
}

func (m Model) applyDone(msg applyDoneMsg) (tea.Model, tea.Cmd) {
	m.run.cancel = nil
	if errors.Is(msg.err, apply.ErrLocked) {
		// Nothing ran: keep the removals so s tries again.
		m.mode = modeBrowse
		m.setStatus("a sync is running, try again shortly; your selection is saved", toneWarn)
		return m, nil
	}
	m.run.res, m.run.err = msg.res, msg.err
	m.run.offset = 0
	m.mode = modeResult
	return m, nil
}

// cancelRun handles ctrl+c while applying: the first stops after the
// current step, the second quits.
func (m Model) cancelRun() (tea.Model, tea.Cmd) {
	if m.run.cancelled {
		return m, tea.Quit
	}
	if m.run.cancel != nil {
		m.run.cancel()
		m.run.cancelled = true
	}
	return m, nil
}

// updateResult leaves the result screen: the saved config becomes the new
// baseline and the machine is observed again.
func (m Model) updateResult(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "enter", "esc":
	case "q":
		if m.run.saveErr == nil {
			return m, tea.Quit
		}
		return m, nil
	default:
		m.scrollPage(msg.String(), len(m.resultLines()))
		return m, nil
	}
	m.mode = modeBrowse
	if m.run.saveErr != nil {
		return m, nil // the draft stays as it was
	}
	m.draft = cloneConfig(m.saved)
	m.unticked = map[itemKey]bool{}
	m.scroll()
	return m.refresh()
}

// actionText is how the confirm screen names an action.
func actionText(a plan.Action) string {
	switch a.Kind {
	case plan.InstallCLI, plan.RemoveCLI:
		return a.Name + " " + a.To
	case plan.SwitchCLI:
		if a.From == "" {
			return a.Name + " " + a.To + " (make active)"
		}
		return fmt.Sprintf("%s %s -> %s", a.Name, a.From, a.To)
	case plan.DeactivateCLI:
		return a.Name + " (unlink from the bin dir)"
	case plan.MoveAside:
		return fmt.Sprintf("%s -> %s", a.From, a.To)
	case plan.BootstrapKrew:
		return "krew"
	case plan.KrewInstall, plan.KrewUninstall:
		return "krew plugin " + a.Name
	case plan.HelmRepoAdd:
		return fmt.Sprintf("helm repo %s (%s)", a.Name, a.Detail)
	case plan.HelmRepoRemove:
		return "helm repo " + a.Name
	case plan.HelmPluginInstall:
		return fmt.Sprintf("helm plugin %s (%s)", a.Name, a.Detail)
	case plan.HelmPluginUninstall:
		return "helm plugin " + a.Name
	}
	return a.String()
}

// Confirm screen groups, in display order.
const (
	groupInstall = iota
	groupSwitch
	groupTakeOver
	groupRemove
	numGroups
)

var groupNames = [numGroups]string{"Install", "Switch", "Take over", "Remove"}

func groupOf(k plan.Kind) int {
	switch k {
	case plan.SwitchCLI:
		return groupSwitch
	case plan.MoveAside:
		return groupTakeOver
	case plan.RemoveCLI, plan.DeactivateCLI, plan.KrewUninstall, plan.HelmRepoRemove, plan.HelmPluginUninstall:
		return groupRemove
	}
	return groupInstall
}

func plural(n int, one, many string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, one)
	}
	return fmt.Sprintf("%d %s", n, many)
}

// confirmLines is the whole confirm screen, before scrolling.
func (m Model) confirmLines() []string {
	s := m.sty
	p := m.run.plan
	out := []string{"  " + s.bold.Render("Review changes"), ""}
	if n := len(p.Errors); n > 0 {
		out = append(out, "  "+s.warn.Bold(true).Render(plural(n, "item", "items")+" can't be applied; y applies the rest"))
		for _, e := range p.Errors {
			out = append(out, m.note(s.warn, "  "+oneLine(e.Error()))...)
		}
		out = append(out, "")
	}
	var groups [numGroups][]plan.Action
	for _, a := range p.Actions {
		g := groupOf(a.Kind)
		groups[g] = append(groups[g], a)
	}
	for g, acts := range groups {
		if len(acts) == 0 {
			continue
		}
		head, body := s.bold, s.text
		switch g {
		case groupRemove:
			head, body = s.err.Bold(true), s.err
		case groupTakeOver:
			head = s.warn.Bold(true)
		}
		title := groupNames[g]
		if g == groupTakeOver {
			title += ": files not managed by dittybag are renamed with .pre-dittybag"
		}
		out = append(out, "  "+head.Render(title))
		for _, a := range acts {
			out = append(out, m.note(body, "  "+actionText(a))...)
		}
		out = append(out, "")
	}
	if len(p.Actions) == 0 {
		out = append(out, "  "+s.dim.Render("No tools change; y saves your selection."), "")
	}
	if len(p.Notices) > 0 {
		out = append(out, "  "+s.bold.Render("Notices"))
		for _, n := range p.Notices {
			out = append(out, m.note(s.dim, "  "+n)...)
		}
	}
	return out
}

// progressLine is one finished action.
func (m Model) progressLine(l progressMsg) []string {
	if l.err != nil {
		return m.note(m.sty.err, "✗ "+l.a.String()+": "+oneLine(l.err.Error()))
	}
	return m.note(m.sty.ok, "✓ "+l.a.String())
}

// applyingLines shows the run so far, newest at the bottom.
func (m Model) applyingLines() []string {
	s := m.sty
	n := len(m.run.plan.Actions)
	head := "  " + s.bold.Render("Applying "+plural(n, "change", "changes"))
	if m.run.ch == nil {
		head = "  " + s.bold.Render("Saving your selection...")
	}
	var lines []string
	for _, l := range m.run.lines {
		lines = append(lines, m.progressLine(l)...)
	}
	if m.run.cancelled {
		lines = append(lines, "  "+s.warn.Render("cancelling after the current step; ctrl+c again quits now"))
	} else if m.run.ch != nil {
		lines = append(lines, "  "+s.dim.Render(fmt.Sprintf("%d of %d done · ctrl+c cancels", len(m.run.lines), n)))
	}
	if h := m.bodyHeight() - 2; len(lines) > h {
		lines = lines[len(lines)-max(0, h):]
	}
	return append([]string{head, ""}, lines...)
}

// resultLines is the whole result screen, before scrolling.
func (m Model) resultLines() []string {
	s := m.sty
	r := m.run
	if r.saveErr != nil {
		out := []string{"  " + s.err.Bold(true).Render("Could not save your selection"), ""}
		out = append(out, m.note(s.err, oneLine(r.saveErr.Error()))...)
		return append(out, "", "  "+s.dim.Render("nothing was changed; enter goes back to your selection"))
	}
	var out []string
	if r.err != nil {
		out = append(out, "  "+s.err.Bold(true).Render("Apply failed; your selection is saved"))
		out = append(out, m.note(s.err, oneLine(r.err.Error()))...)
	} else {
		sum := fmt.Sprintf("Done: %s, %d failed", plural(len(r.res.Done), "change", "changes"), len(r.res.Failed))
		st := s.ok.Bold(true)
		if len(r.res.Failed) > 0 || len(r.plan.Errors) > 0 {
			st = s.warn.Bold(true)
		}
		out = append(out, "  "+st.Render(sum))
	}
	if r.cancelled {
		out = append(out, "  "+s.warn.Render("cancelled; the remaining steps did not run"))
	}
	out = append(out, "")
	for _, f := range r.res.Failed {
		out = append(out, m.progressLine(progressMsg{a: f.Action, err: f.Err})...)
	}
	for _, a := range r.res.Done {
		out = append(out, m.progressLine(progressMsg{a: a})...)
	}
	if len(r.plan.Errors) > 0 {
		out = append(out, "", "  "+s.warn.Bold(true).Render("Not applied"))
		for _, e := range r.plan.Errors {
			out = append(out, m.note(s.warn, "  "+oneLine(e.Error()))...)
		}
	}
	return out
}

// page shows lines from the scroll offset, marking what is cut off.
func (m Model) page(lines []string) []string {
	h := m.bodyHeight()
	if len(lines) <= h {
		return lines
	}
	off := max(0, min(m.run.offset, len(lines)-h))
	out := append([]string(nil), lines[off:off+h]...)
	if rest := len(lines) - off - h; rest > 0 {
		out[h-1] = "  " + m.sty.dim.Render(fmt.Sprintf("... %d more lines, j/k scroll", rest+1))
	}
	return out
}

// flowStatus is the status line on the confirm, applying and result screens.
func (m Model) flowStatus() string {
	s := m.sty
	switch m.mode {
	case modeConfirm:
		return " " + s.accentBold.Render("Apply these changes? [y/N]")
	case modeResult:
		return " " + s.dim.Render("enter continue")
	}
	return ""
}
