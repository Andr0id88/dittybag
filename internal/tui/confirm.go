package tui

import (
	"context"
	"errors"
	"fmt"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/Andr0id88/kgear/internal/apply"
	"github.com/Andr0id88/kgear/internal/config"
	"github.com/Andr0id88/kgear/internal/plan"
)

// Messages of the apply flow.
type (
	savedMsg struct {
		cfg *config.Config
		err error
	}
	applyDoneMsg struct {
		res      apply.Result
		err      error
		takeover hint
	}
)

// run is the state of one confirm, save and apply pass.
type run struct {
	plan      plan.Plan
	offset    int // confirm and result scroll
	id        int // tells this run's messages from an older run's
	ch        chan tea.Msg
	buf       *progressBuf // Progress events waiting for the next frame
	cancel    context.CancelFunc
	cancelled bool
	skipped   bool          // cancelled while saving: Apply never ran
	removals  plan.Removals // what the plan was asked to remove
	saveErr   error
	err       error // setup failure from Apply
	res       apply.Result
	takeover  hint // what `kgear takeover` would still do
	// reobserved is set when Apply's end started the observe that the
	// browse screen shows next; leaving the result screen then waits for
	// it instead of starting another.
	reobserved bool

	// The applying screen: one step per planned action, drawn as rows.
	steps   []step
	rows    []applyRow
	samples []sample // bytes downloaded per frame, for the speed
	follow  bool     // keep the work in progress in view
	listOff int      // the first row line when not following

	started, ended time.Time // Apply's run, for the result screen
}

// newRun is the run of plan p, nothing done yet.
func newRun(p plan.Plan, removals plan.Removals) run {
	return run{plan: p, removals: removals, steps: make([]step, len(p.Actions)), rows: planRows(p), follow: true}
}

// hint is the takeover plan in brief.
type hint struct {
	copies int
	path   bool
}

// startApply builds the plan and opens the confirm screen.
func (m Model) startApply() (tea.Model, tea.Cmd) {
	if m.saving {
		m.setStatus("still saving, try again", toneDim)
		return m, nil
	}
	if m.st == nil || m.loading {
		m.setStatus("still checking versions, try again in a moment", toneWarn)
		return m, nil
	}
	p := plan.Build(m.draft, *m.st, plan.Apply, m.Removals())
	if len(p.Actions)+len(p.Errors) == 0 && !m.dirty() {
		m.setStatus("nothing to apply", toneDim)
		return m, nil
	}
	m.run = newRun(p, m.Removals())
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
	h := m.pageHeight()
	step := map[string]int{"down": 1, "j": 1, "up": -1, "k": -1}[k]
	switch k {
	case "pgdown", "ctrl+d":
		step = max(1, h-1)
	case "pgup", "ctrl+u":
		step = -max(1, h-1)
	}
	m.run.offset = max(0, min(m.run.offset+step, n-h))
}

// scrollBy moves the confirm or result screen by d lines.
func (m *Model) scrollBy(d, n int) {
	m.run.offset = max(0, min(m.run.offset+d, n-m.pageHeight()))
}

// gotSaved runs the plan once the config is on disk: Apply resolves helm and
// krew from the saved config.
func (m Model) gotSaved(msg savedMsg) (tea.Model, tea.Cmd) {
	if errors.Is(msg.err, ErrConfigChanged) || errors.Is(msg.err, apply.ErrLocked) {
		// Nothing was written and nothing runs; the draft stays.
		m.mode = modeBrowse
		m.setStatus(saveErrText(msg.err), toneWarn)
		return m, nil
	}
	if msg.err != nil {
		m.run.saveErr = msg.err
		m.run.offset = 0
		m.mode = modeResult
		return m, nil
	}
	m.saved = cloneConfig(msg.cfg)
	m.d.FirstRun = false
	if m.run.cancelled {
		m.run.skipped = true
		m.run.offset = 0
		m.mode = modeResult
		return m, nil
	}
	ctx, cancel := context.WithCancel(m.ctx)
	ch := make(chan tea.Msg, 16)
	m.runSeq++
	m.run.id, m.run.ch, m.run.cancel, m.run.buf = m.runSeq, ch, cancel, &progressBuf{}
	m.run.started = m.now()
	ap, p, tk, id, buf := m.d.Apply, m.run.plan, m.d.Takeover, m.run.id, m.run.buf
	// Events become messages: Progress waits in buf for the next frame,
	// everything else goes out in order.
	on := func(e apply.Event) {
		if e.Kind == apply.Progress {
			buf.put(e)
			return
		}
		ch <- runEventMsg{id: id, e: e}
	}
	start := func() tea.Msg {
		go func() {
			defer cancel()
			if ap == nil {
				ch <- applyDoneMsg{err: errors.New("applying is not available")}
				return
			}
			res, err := ap(ctx, p, on)
			done := applyDoneMsg{res: res, err: err}
			if err == nil && tk != nil {
				done.takeover.copies, done.takeover.path = tk(ctx)
			}
			ch <- done
		}()
		return <-ch
	}
	return m, tea.Batch(start, m.nextFrame(), m.spin.Tick)
}

// gotEvent records one event of the current run and waits for the next.
func (m Model) gotEvent(msg runEventMsg) (tea.Model, tea.Cmd) {
	if msg.id == m.run.id {
		m.run.event(msg.e)
	}
	return m, m.waitRun()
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
	m.run.res, m.run.err, m.run.takeover = msg.res, msg.err, msg.takeover
	// Home's word on old copies: the run's own when it asked, else asked
	// again (an apply that failed to start never asked). Either way an
	// older request still running no longer counts.
	m.tkHintSeq++
	var hintCmd tea.Cmd
	switch {
	case m.d.Takeover == nil:
	case msg.err == nil:
		m.tkHint, m.tkHintKnown = msg.takeover, true
	default:
		hintCmd = m.loadTakeoverHint()
	}
	m.run.ended = m.now()
	m.run.offset = 0
	m.mode = modeResult
	// Observe the machine now, while the result is read, so the list is
	// usually fresh by the time the user goes back to it. Until then the
	// rows the run touched say checking...
	if m.d.Observe != nil {
		m.stale = map[itemKey]bool{}
		for _, a := range m.run.plan.Actions {
			if k, ok := actionKey(a); ok {
				m.stale[k] = true
			}
		}
	}
	m.run.reobserved = true
	m, observe := m.refresh()
	m, doctor := m.runDoctor(false) // the Health tab shows the machine as it is now
	var index tea.Cmd
	for _, a := range msg.res.Done {
		if a.Kind == plan.BootstrapKrew {
			m.krewIdxErr, m.krewIdxDone = nil, false
			index = m.loadKrewIndex()
			break
		}
	}
	return m, tea.Batch(observe, doctor, hintCmd, index)
}

// cancelRun handles ctrl+c while saving or applying: the first stops after
// the current step (or before applying at all), the second quits.
func (m Model) cancelRun() (tea.Model, tea.Cmd) {
	if m.run.cancelled {
		return m, tea.Quit
	}
	m.run.cancelled = true
	if m.run.cancel != nil {
		m.run.cancel()
	}
	return m, nil
}

// updateResult leaves the result screen: the saved config becomes the new
// baseline and the machine is observed again.
func (m Model) updateResult(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "enter":
		if m.offersTakeover() {
			return m.openTakeover(modeResult)
		}
	case "esc":
	case "q":
		if m.run.saveErr == nil {
			return m, tea.Quit
		}
		return m, nil
	case "t":
		if m.offersTakeover() {
			return m.openTakeover(modeResult)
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
	restore := m.holdCursor()
	m.draft = cloneConfig(m.saved)
	m.unticked = m.pendingRemovals()
	m.invalidate()
	m.undo, m.redo = nil, nil // the steps were relative to the old selection
	restore()
	m.scroll()
	if m.run.reobserved {
		return m, nil // observed when Apply finished; loading until it returns
	}
	return m.refresh()
}

// pendingRemovals is what stays unticked after a run: every removal whose
// actions did not all complete. When Apply never ran, that is all of them.
func (m Model) pendingRemovals() map[itemKey]bool {
	r := m.run
	nothingRan := r.err != nil || r.skipped
	done := map[plan.Action]bool{}
	for _, a := range r.res.Done {
		done[a] = true
	}
	finished := map[itemKey]bool{} // has removal actions, all done
	for _, a := range r.plan.Actions {
		k, ok := removalKey(a)
		if !ok {
			continue
		}
		if _, seen := finished[k]; !seen {
			finished[k] = true
		}
		if !done[a] {
			finished[k] = false
		}
	}
	keep := map[itemKey]bool{}
	add := func(kd kind, names []string) {
		for _, n := range names {
			k := itemKey{kd, n}
			if nothingRan || !finished[k] {
				keep[k] = true
			}
		}
	}
	add(kindCLI, r.removals.CLIs)
	add(kindKrew, r.removals.KrewPlugins)
	add(kindRepo, r.removals.HelmRepos)
	add(kindPlugin, r.removals.HelmPlugins)
	return keep
}

// actionKey is the item an action changes; krew's bootstrap belongs to no
// row.
func actionKey(a plan.Action) (itemKey, bool) {
	switch a.Kind {
	case plan.InstallCLI, plan.SwitchCLI, plan.MoveAside:
		return itemKey{kindCLI, a.Name}, true
	case plan.KrewInstall:
		return itemKey{kindKrew, a.Name}, true
	case plan.HelmRepoAdd:
		return itemKey{kindRepo, a.Name}, true
	case plan.HelmPluginInstall:
		return itemKey{kindPlugin, a.Name}, true
	}
	return removalKey(a)
}

// removalKey is the item a removal action belongs to.
func removalKey(a plan.Action) (itemKey, bool) {
	switch a.Kind {
	case plan.RemoveCLI, plan.DeactivateCLI:
		return itemKey{kindCLI, a.Name}, true
	case plan.KrewUninstall:
		return itemKey{kindKrew, a.Name}, true
	case plan.HelmRepoRemove:
		return itemKey{kindRepo, a.Name}, true
	case plan.HelmPluginUninstall:
		return itemKey{kindPlugin, a.Name}, true
	}
	return itemKey{}, false
}

// notRun lists the planned actions Apply neither did nor failed.
func (r run) notRun() []plan.Action {
	if r.skipped || r.err != nil {
		return r.plan.Actions
	}
	left := map[plan.Action]int{}
	for _, a := range r.res.Done {
		left[a]++
	}
	for _, f := range r.res.Failed {
		left[f.Action]++
	}
	var out []plan.Action
	for i, a := range r.plan.Actions {
		if left[a] > 0 {
			left[a]--
			continue
		}
		if i < len(r.steps) && r.steps[i].state == stepUnchanged {
			continue // it ran and changed nothing
		}
		out = append(out, a)
	}
	return out
}

// removalCount is the number of removal actions in the plan.
func (r run) removalCount() int {
	n := 0
	for _, a := range r.plan.Actions {
		if groupOf(a.Kind) == groupRemove {
			n++
		}
	}
	return n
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
	w := m.inner().w - 1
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
		out = append(out, m.ruleTitle(2, head.Render(groupNames[g])+" "+s.faint.Render(fmt.Sprint(len(acts))), w))
		if g == groupTakeOver {
			out = append(out, m.note(s.dim, "  files not managed by kgear are renamed with .pre-kgear")...)
		}
		for _, a := range acts {
			out = append(out, m.note(body, "  "+actionText(a))...)
		}
		out = append(out, "")
	}
	if len(p.Actions) == 0 {
		out = append(out, "  "+s.dim.Render("No tools change; y saves your selection."), "")
	}
	installs := 0
	for _, a := range p.Actions {
		if a.Kind == plan.InstallCLI {
			installs++
		}
	}
	if installs > 1 {
		out = append(out, "  "+s.dim.Render(fmt.Sprintf("downloads run %d at a time", apply.DefaultParallel)), "")
	}
	if len(p.Notices) > 0 {
		out = append(out, m.ruleTitle(2, s.bold.Render("Notices"), w))
		for _, n := range p.Notices {
			out = append(out, m.note(s.dim, "  "+n)...)
		}
	}
	return out
}

// outcomeLine is one finished action on the result screen: the glyph in
// the outcome's colour, the action plain (a failure's error in red).
func (m Model) outcomeLine(a plan.Action, err error) []string {
	s := m.sty
	glyph, st, text := s.ok.Render("✓"), s.text, a.String()
	if err != nil {
		glyph, st, text = s.err.Bold(true).Render("✗"), s.err, a.String()+": "+oneLine(err.Error())
	}
	lines := wrapLines(st, text, max(10, m.inner().w-6), 3)
	for i := range lines {
		if i == 0 {
			lines[i] = "  " + glyph + " " + lines[i]
		} else {
			lines[i] = "    " + lines[i]
		}
	}
	return lines
}

// resultLines is the whole result screen, before scrolling.
func (m Model) resultLines() []string {
	s := m.sty
	r := m.run
	w := m.inner().w - 1
	if r.saveErr != nil {
		out := []string{m.headline(s.headErr, "✗", "Could not save your selection"), ""}
		out = append(out, m.note(s.err, oneLine(r.saveErr.Error()))...)
		return append(out, "", "  "+s.dim.Render("nothing was changed; enter goes back to your selection"))
	}
	var out []string
	switch {
	case r.skipped:
		out = append(out, m.headline(s.headWarn, "!", "cancelled before applying; your selection is saved"))
	case r.err != nil:
		out = append(out, m.headline(s.headErr, "✗", "Apply failed; your selection is saved"))
		out = append(out, m.note(s.err, oneLine(r.err.Error()))...)
	default:
		verb := "Done"
		switch {
		case r.cancelled:
			verb = "Stopped"
		case r.outcome() == toneErr:
			verb = "Failed" // nothing was done and something failed
		}
		if !r.started.IsZero() {
			verb += " in " + fmtDuration(r.ended.Sub(r.started))
		}
		sum := fmt.Sprintf("%s: %s, %d failed", verb, plural(len(r.res.Done), "change", "changes"), len(r.res.Failed))
		if n := len(r.notRun()); n > 0 {
			sum += fmt.Sprintf(", %d not run", n)
		}
		st, g := s.headOK, "✓"
		switch r.outcome() {
		case toneErr:
			st, g = s.headErr, "✗"
		case toneWarn:
			st, g = s.headWarn, "!"
		}
		out = append(out, m.headline(st, g, sum))
	}
	if r.cancelled && !r.skipped {
		out = append(out, "  "+s.warn.Render("cancelled; the remaining steps did not run"))
	}
	out = append(out, "")
	for _, f := range r.res.Failed {
		out = append(out, m.outcomeLine(f.Action, f.Err)...)
	}
	for _, a := range r.res.Done {
		out = append(out, m.outcomeLine(a, nil)...)
	}
	if left := r.notRun(); len(left) > 0 {
		out = append(out, "", m.ruleTitle(2, s.warn.Bold(true).Render("Not run"), w))
		for _, a := range left {
			st := s.dim
			if groupOf(a.Kind) == groupRemove {
				st = s.err
			}
			out = append(out, m.note(st, "  "+actionText(a))...)
		}
	}
	if len(r.plan.Errors) > 0 {
		out = append(out, "", m.ruleTitle(2, s.warn.Bold(true).Render("Not applied"), w))
		for _, e := range r.plan.Errors {
			out = append(out, m.note(s.warn, "  "+oneLine(e.Error()))...)
		}
	}
	if t := r.takeover.text(); m.offersTakeover() {
		out = append(out, "")
		if body := m.inner(); 2+len(t) <= body.w {
			out = append(out, "  "+s.warn.Render(t)) // one line where it fits
		} else {
			out = append(out, m.note(s.warn, t)...)
		}
	}
	return out
}

// headline is the result screen's banner: the outcome on the colour of
// its status (reversed without colour), glyph first so it does not rely on
// the colour.
func (m Model) headline(st lipgloss.Style, glyph, text string) string {
	return "  " + st.Render(" "+glyph+" "+truncate(text, max(1, m.inner().w-8))+" ")
}

// outcome is how a run that got to apply ended, for the result banner and
// the header alike: an error when nothing was done and something failed, a
// warning when anything failed, did not run or was cancelled (or the plan
// had items it could not apply), else ok.
func (r run) outcome() tone {
	failed, done := len(r.res.Failed), len(r.res.Done)
	switch {
	case failed > 0 && done == 0:
		return toneErr
	case failed > 0 || r.cancelled || len(r.notRun()) > 0 || len(r.plan.Errors) > 0:
		return toneWarn
	}
	return toneOK
}

// text is the result screen's one line about takeover, "" when there is
// nothing to take over.
func (h hint) text() string {
	switch {
	case h.copies == 1:
		return "1 old copy still shadows managed tools: t shows how to remove it"
	case h.copies > 1:
		return fmt.Sprintf("%d old copies still shadow managed tools: t shows how to remove them", h.copies)
	case h.path:
		return "managed tools are not first on PATH: t shows how to fix it"
	}
	return ""
}

// offersTakeover reports whether the result screen offers t: an apply ran
// and old copies (or PATH) still need the user.
func (m Model) offersTakeover() bool {
	r := m.run
	return r.saveErr == nil && r.err == nil && !r.skipped && r.takeover.text() != ""
}

// page shows lines from the scroll offset, marking what is cut off.
func (m Model) page(lines []string) []string { return m.pageAt(lines, m.run.offset) }

// pageAt is page from offset off.
func (m Model) pageAt(lines []string, off int) []string {
	h := m.pageHeight()
	if len(lines) <= h {
		return lines
	}
	off = max(0, min(off, len(lines)-h))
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
		n, rm := len(m.run.plan.Actions), m.run.removalCount()
		if n == 0 {
			return " " + s.accentBold.Render("Save your selection? [y/N]")
		}
		q := s.accentBold.Render("Apply " + plural(n, "change", "changes"))
		if rm > 0 {
			q += s.accentBold.Render(" (") + s.err.Bold(true).Render(plural(rm, "removal", "removals")) + s.accentBold.Render(")")
		}
		return " " + q + s.accentBold.Render("? [y/N]")
	case modeCron:
		switch {
		case m.cronAsk.refusal != nil:
			return " " + s.err.Render("kgear cannot put this binary in the crontab")
		case m.cronAsk.install:
			return " " + s.accentBold.Render("Install the cron line? [y/N]")
		}
		return " " + s.accentBold.Render("Remove the cron line? [y/N]")
	}
	return ""
}
