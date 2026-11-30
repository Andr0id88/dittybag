package tui

import (
	"fmt"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/Andr0id88/dittybag/internal/apply"
	"github.com/Andr0id88/dittybag/internal/plan"
)

// frameEvery is how often the applying screen takes in download progress:
// at most ten updates a second per download reach the model.
const frameEvery = 100 * time.Millisecond

// speedWindow is how far back the download speed is averaged.
const speedWindow = time.Second

// Messages of a running apply. Started, Finished and Unchanged events come
// one by one, in the order Apply sent them; Progress events are coalesced
// into the next frame.
type (
	runEventMsg struct {
		id int
		e  apply.Event
	}
	applyFrameMsg struct {
		id       int
		at       time.Time
		progress []apply.Event
	}
)

// progressBuf keeps the latest Progress event of each step until the next
// frame takes them: a fast download cannot flood the event loop.
type progressBuf struct {
	mu     sync.Mutex
	latest map[int]apply.Event
	order  []int
}

func (b *progressBuf) put(e apply.Event) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.latest == nil {
		b.latest = map[int]apply.Event{}
	}
	if _, ok := b.latest[e.Step]; !ok {
		b.order = append(b.order, e.Step)
	}
	b.latest[e.Step] = e
}

// take returns the buffered events, one per step, and empties the buffer.
func (b *progressBuf) take() []apply.Event {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]apply.Event, 0, len(b.order))
	for _, s := range b.order {
		out = append(out, b.latest[s])
	}
	b.latest, b.order = nil, nil
	return out
}

// stepState is how far one planned action got.
type stepState int

const (
	stepPending stepState = iota
	stepRunning
	stepDone
	stepUnchanged
	stepFailed
)

func (s stepState) terminal() bool { return s >= stepDone }

// step is what the events said about one planned action.
type step struct {
	state       stepState
	bytes       bool  // a download reported progress
	done, total int64 // bytes; total < 0 when unknown
	changes     int   // Finished events without error
	err         error
}

// downloading reports whether a download runs: started, and not all its
// bytes in. Only an InstallCLI downloads.
func (s step) downloading(k plan.Kind) bool {
	return k == plan.InstallCLI && s.state == stepRunning && (!s.bytes || s.total <= 0 || s.done < s.total)
}

// applyRow is one row of the applying screen: one action, or a CLI install
// together with the switch that follows it.
type applyRow struct{ steps []int }

// planRows groups the plan into rows, in plan order.
func planRows(p plan.Plan) []applyRow {
	var rows []applyRow
	for i := 0; i < len(p.Actions); i++ {
		a := p.Actions[i]
		if a.Kind == plan.InstallCLI && i+1 < len(p.Actions) {
			if n := p.Actions[i+1]; n.Kind == plan.SwitchCLI && n.Name == a.Name && n.To == a.To {
				rows = append(rows, applyRow{steps: []int{i, i + 1}})
				i++
				continue
			}
		}
		rows = append(rows, applyRow{steps: []int{i}})
	}
	return rows
}

// sample is the bytes downloaded so far at one frame.
type sample struct {
	at    time.Time
	bytes int64
}

// event records what an event says about its step.
func (r *run) event(e apply.Event) {
	if e.Step < 0 || e.Step >= len(r.steps) {
		return
	}
	s := &r.steps[e.Step]
	switch e.Kind {
	case apply.Started:
		if s.state == stepPending {
			s.state = stepRunning
		}
	case apply.Progress:
		if s.state.terminal() {
			return // a frame taken before the step ended
		}
		s.state, s.bytes, s.done, s.total = stepRunning, true, e.Done, e.Total
	case apply.Finished:
		switch {
		case e.Err != nil:
			if s.state != stepFailed {
				s.state, s.err = stepFailed, e.Err
			}
		case s.state != stepFailed:
			s.state = stepDone
			s.changes++
		}
	case apply.Unchanged:
		if s.state != stepFailed {
			s.state = stepUnchanged
		}
	}
}

// frame takes in a frame's progress and records the bytes for the speed.
func (r *run) frame(msg applyFrameMsg) {
	for _, e := range msg.progress {
		r.event(e)
	}
	var total int64
	for _, s := range r.steps {
		if s.bytes {
			total += s.done
		}
	}
	r.samples = append(r.samples, sample{msg.at, total})
	// Keep one sample older than the window as its start.
	cut := 0
	for i, s := range r.samples {
		if msg.at.Sub(s.at) > speedWindow {
			cut = i
		}
	}
	r.samples = r.samples[cut:]
}

// speed is the bytes per second over the last second, 0 when unknown.
func (r run) speed() float64 {
	if len(r.samples) < 2 {
		return 0
	}
	// From the oldest sample inside the window (or the one before the
	// last, when the frames are further apart) to the last.
	n := len(r.samples) - 1
	last, i := r.samples[n], 0
	for i < n-1 && last.at.Sub(r.samples[i].at) > speedWindow {
		i++
	}
	first := r.samples[i]
	dt := last.at.Sub(first.at).Seconds()
	if dt <= 0 {
		return 0
	}
	return float64(last.bytes-first.bytes) / dt
}

// rowState is how a row is drawn.
type rowState int

const (
	rowPending rowState = iota
	rowRunning
	rowDone
	rowUnchanged
	rowFailed
	rowNotRun
	rowInstalled // cancelled after the install, before the switch
)

// state is the row's state and, when it failed, the first error.
func (r run) state(row applyRow) (rowState, error) {
	terminal, unchanged, started := 0, 0, false
	for _, i := range row.steps {
		s := r.steps[i]
		switch {
		case s.state == stepFailed:
			return rowFailed, s.err
		case s.state.terminal():
			terminal++
			if s.state == stepUnchanged {
				unchanged++
			}
		}
		if s.state == stepRunning {
			started = true
		}
	}
	switch {
	case terminal == len(row.steps) && unchanged == terminal:
		return rowUnchanged, nil
	case terminal == len(row.steps):
		return rowDone, nil
	case r.cancelled && !started && terminal > 0:
		return rowInstalled, nil // its switch will not get its turn
	case r.cancelled && !started:
		return rowNotRun, nil // it will not get its turn
	case started || terminal > 0:
		return rowRunning, nil
	}
	return rowPending, nil
}

// rowLabel names what a row changes, without a verb: the status says what
// happens to it.
func rowLabel(a plan.Action, pair *plan.Action) string {
	switch a.Kind {
	case plan.InstallCLI:
		if pair != nil && pair.From != "" {
			return fmt.Sprintf("%s %s -> %s", a.Name, pair.From, a.To)
		}
		return a.Name + " " + a.To
	case plan.SwitchCLI:
		if a.From != "" {
			return fmt.Sprintf("%s %s -> %s", a.Name, a.From, a.To)
		}
		return a.Name + " " + a.To
	case plan.RemoveCLI:
		return a.Name + " " + a.To
	case plan.DeactivateCLI:
		return a.Name
	case plan.MoveAside:
		return a.From
	case plan.BootstrapKrew:
		return "krew"
	case plan.KrewUpdateIndex:
		return "krew index"
	case plan.KrewUpgradeAll:
		return "krew plugins"
	case plan.KrewInstall, plan.KrewUninstall:
		return "krew plugin " + a.Name
	case plan.HelmRepoAdd, plan.HelmRepoRemove:
		return "helm repo " + a.Name
	case plan.HelmRepoUpdate:
		return "helm repos"
	case plan.HelmPluginInstall, plan.HelmPluginUpdate, plan.HelmPluginUninstall:
		return "helm plugin " + a.Name
	}
	return a.String()
}

// verbs are what happens to a row: before, while and after.
func verbs(k plan.Kind) (todo, doing, done string) {
	switch k {
	case plan.InstallCLI, plan.BootstrapKrew, plan.KrewInstall, plan.HelmPluginInstall:
		return "install", "installing", "installed"
	case plan.SwitchCLI:
		return "activate", "activating", "activated"
	case plan.RemoveCLI, plan.HelmRepoRemove:
		return "remove", "removing", "removed"
	case plan.DeactivateCLI:
		return "unlink", "unlinking", "unlinked"
	case plan.MoveAside:
		return "move aside", "moving aside", "moved aside"
	case plan.KrewUpdateIndex, plan.HelmRepoUpdate, plan.HelmPluginUpdate:
		return "update", "updating", "updated"
	case plan.KrewUpgradeAll:
		return "upgrade", "upgrading", "upgraded"
	case plan.KrewUninstall, plan.HelmPluginUninstall:
		return "uninstall", "uninstalling", "uninstalled"
	case plan.HelmRepoAdd:
		return "add", "adding", "added"
	}
	return "run", "running", "done"
}

// fmtBytes is n in kB below 1 MB, else in MB, with one decimal.
func fmtBytes(n float64) string {
	if n < 1e6 {
		return fmt.Sprintf("%.1f kB", n/1e3)
	}
	return fmt.Sprintf("%.1f MB", n/1e6)
}

// fmtBytesOf is done/total in the unit of total: "12.3/48.0 MB".
func fmtBytesOf(done, total int64) string {
	if total < 1e6 {
		return fmt.Sprintf("%.1f/%.1f kB", float64(done)/1e3, float64(total)/1e3)
	}
	return fmt.Sprintf("%.1f/%.1f MB", float64(done)/1e6, float64(total)/1e6)
}

// fmtDuration is a run's length: tenths below ten seconds, else seconds.
func fmtDuration(d time.Duration) string {
	if d < 10*time.Second {
		return d.Round(100 * time.Millisecond).String()
	}
	return d.Round(time.Second).String()
}

// bar draws a progress bar w cells wide in the theme's bar tones (# and -
// without colour).
func (m Model) bar(frac float64, w int) string {
	s := m.sty
	frac = max(0, min(1, frac))
	full := int(frac*float64(w) + 0.5)
	return s.barFull.Render(strings.Repeat(s.th.barFullCh, full)) + s.barEmpty.Render(strings.Repeat(s.th.barEmptyCh, w-full))
}

// rowLines draws one row of the applying screen in width w, with the
// label column labelW wide; a failed row's error follows, wrapped.
func (m Model) rowLines(row applyRow, w, labelW int) []string {
	s := m.sty
	r := m.run
	first := r.plan.Actions[row.steps[0]]
	last := r.plan.Actions[row.steps[len(row.steps)-1]]
	var pair *plan.Action
	if len(row.steps) > 1 {
		pair = &last
	}
	label := ansi.Truncate(rowLabel(first, pair), labelW, "…")
	label += strings.Repeat(" ", max(0, labelW-lipgloss.Width(label)))
	todo, _, _ := verbs(first.Kind)
	_, _, done := verbs(last.Kind)
	st, err := r.state(row)
	line := func(glyph, text, status string) []string {
		return []string{"  " + glyph + " " + text + "  " + status}
	}
	switch st {
	case rowPending:
		return line(s.faint.Render("·"), s.faint.Render(label), s.faint.Render(todo))
	case rowNotRun:
		return line(s.faint.Render("-"), s.faint.Render(label), s.faint.Render("not run"))
	case rowInstalled:
		return line(s.dim.Render("-"), s.text.Render(label), s.warn.Render("installed, not activated"))
	case rowUnchanged:
		return line(s.dim.Render("✓"), s.dim.Render(label), s.dim.Render("no change"))
	case rowDone:
		if first.Kind == plan.KrewUpgradeAll {
			n := 0
			for _, i := range row.steps {
				n += r.steps[i].changes
			}
			done += fmt.Sprintf(" %s", plural(n, "plugin", "plugins"))
		}
		return line(s.ok.Render("✓"), s.text.Render(label), s.dim.Render(done))
	case rowFailed:
		out := line(s.err.Render("✗"), s.text.Render(label), s.err.Render("failed"))
		for _, l := range noteLinesN(s.err, oneLine(err.Error()), w-2, 3) {
			out = append(out, "  "+l)
		}
		return out
	}
	// Running: which step, and how far its download got.
	spin := s.accent.Render(m.spin.View())
	cur := row.steps[0]
	for _, i := range row.steps {
		if !r.steps[i].state.terminal() {
			cur = i
			break
		}
	}
	cs := r.steps[cur]
	a := r.plan.Actions[cur]
	_, doing, _ := verbs(a.Kind)
	room := w - 7 - labelW // after "  ⠋ ", the label and the gap, one cell spare
	switch {
	case r.cancelled && cs.downloading(a.Kind):
		doing = "cancelling" // the download is aborting
	case cs.downloading(a.Kind) && cs.bytes && cs.total > 0:
		frac := float64(cs.done) / float64(cs.total)
		text := fmt.Sprintf("%3d%%  %s", int(frac*100), fmtBytesOf(cs.done, cs.total))
		// Pad to the widest usual text so the bars of all rows line up.
		text += strings.Repeat(" ", max(0, len("100%  999.9/999.9 MB")-lipgloss.Width(text)))
		if bw := min(40, room-lipgloss.Width(text)-1); bw >= 6 {
			return line(spin, s.text.Render(label), m.bar(frac, bw)+" "+s.dim.Render(text))
		}
		return line(spin, s.text.Render(label), s.dim.Render(text))
	case cs.downloading(a.Kind) && cs.bytes:
		return line(spin, s.text.Render(label), s.dim.Render(fmtBytes(float64(cs.done))))
	case cs.downloading(a.Kind):
		doing = "downloading"
	case a.Kind == plan.InstallCLI && cs.bytes:
		doing = "downloaded" // verified, waiting for its turn to install
	}
	return line(spin, s.text.Render(label), s.dim.Render(doing))
}

// applyRowLines draws every row in width w; starts holds the first line of
// each row.
func (m Model) applyRowLines(w int) (lines []string, starts []int) {
	labelW := 0
	r := m.run
	for _, row := range r.rows {
		first := r.plan.Actions[row.steps[0]]
		var pair *plan.Action
		if len(row.steps) > 1 {
			pair = &r.plan.Actions[row.steps[1]]
		}
		labelW = max(labelW, lipgloss.Width(rowLabel(first, pair)))
	}
	// Leave room for a status of about 32 cells; long labels are cut.
	labelW = max(1, min(labelW, max(12, w-6-32)))
	for _, row := range r.rows {
		starts = append(starts, len(lines))
		lines = append(lines, m.rowLines(row, w, labelW)...)
	}
	return lines, starts
}

// rowsHeight is how many row lines the applying screen shows at once.
func (m Model) rowsHeight() int { return max(1, m.pageHeight()-4) }

// applyOffset is the first row line shown: the one the user scrolled to,
// or, while following, the line before the first row still to finish.
func (m Model) applyOffset(lines []string, starts []int) int {
	h := m.rowsHeight()
	maxOff := max(0, len(lines)-h)
	if !m.run.follow {
		return max(0, min(m.run.listOff, maxOff))
	}
	for i, row := range m.run.rows {
		if st, _ := m.run.state(row); st == rowRunning || st == rowPending {
			return max(0, min(starts[i]-1, maxOff))
		}
	}
	return maxOff
}

// scrollApplying moves the applying screen's rows by d lines; it stops
// following until G or end.
func (m *Model) scrollApplying(d int) {
	body := m.inner()
	lines, starts := m.applyRowLines(body.w)
	maxOff := max(0, len(lines)-m.rowsHeight())
	off := m.applyOffset(lines, starts)
	m.run.listOff = max(0, min(off+d, maxOff))
	m.run.follow = false
}

// updateApplying handles the keys of the applying screen: scrolling only;
// ctrl+c is handled before.
func (m Model) updateApplying(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	h := m.rowsHeight()
	switch msg.String() {
	case "down", "j":
		m.scrollApplying(1)
	case "up", "k":
		m.scrollApplying(-1)
	case "pgdown", "ctrl+d":
		m.scrollApplying(max(1, h-1))
	case "pgup", "ctrl+u":
		m.scrollApplying(-max(1, h-1))
	case "home", "g":
		m.scrollApplying(-1 << 30)
	case "end", "G":
		m.run.follow = true
	}
	return m, nil
}

// applyScrolls reports whether the rows do not all fit.
func (m Model) applyScrolls() bool {
	body := m.inner()
	lines, _ := m.applyRowLines(body.w)
	return len(lines) > m.rowsHeight()
}

// overallLine sums up the run in width w: steps done, downloads, speed,
// and how to cancel. The cancel hint always shows; the speed and then the
// download count give way when the line would not fit.
func (m Model) overallLine(w int) string {
	s := m.sty
	r := m.run
	n, done, dl := len(r.plan.Actions), 0, 0
	for i, st := range r.steps {
		if st.state.terminal() {
			done++
		}
		if !r.cancelled && st.downloading(r.plan.Actions[i].Kind) {
			dl++ // an aborting download is no longer counted
		}
	}
	parts := []string{fmt.Sprintf("%d of %d done", done, n)}
	if dl > 0 {
		parts = append(parts, fmt.Sprintf("%d downloading", dl))
		if sp := r.speed(); sp > 0 {
			parts = append(parts, fmtBytes(sp)+"/s")
		}
	}
	hint, hintSty := "ctrl+c cancels", s.dim
	if r.cancelled {
		hint, hintSty = "cancelling; ctrl+c again quits now", s.warn
	}
	for k := len(parts); k >= 0; k-- {
		head := strings.Join(parts[:k], " · ")
		if head != "" {
			head += " · "
		}
		if k == 0 || 2+lipgloss.Width(head+hint) <= w {
			return "  " + s.dim.Render(head) + hintSty.Render(hint)
		}
	}
	return ""
}

// applyingLines is the applying screen: a heading, the rows (scrolled to
// keep the work in progress in view) and the overall line.
func (m Model) applyingLines() []string {
	s := m.sty
	n := len(m.run.plan.Actions)
	if m.run.ch == nil {
		return []string{"  " + s.bold.Render("Saving your selection..."), ""}
	}
	out := []string{"  " + s.bold.Render("Applying "+plural(n, "change", "changes")), ""}
	body := m.inner()
	lines, starts := m.applyRowLines(body.w)
	off := m.applyOffset(lines, starts)
	end := min(len(lines), off+m.rowsHeight())
	out = append(out, lines[off:end]...)
	return append(out, "", m.overallLine(body.w))
}

// nextFrame takes the buffered progress after frameEvery.
func (m Model) nextFrame() tea.Cmd {
	id, buf, every := m.run.id, m.run.buf, m.frameEvery
	return tea.Tick(every, func(t time.Time) tea.Msg {
		return applyFrameMsg{id: id, at: t, progress: buf.take()}
	})
}

// gotFrame applies a frame of the current run and asks for the next one.
func (m Model) gotFrame(msg applyFrameMsg) (tea.Model, tea.Cmd) {
	if msg.id != m.run.id || m.mode != modeApplying || m.run.ch == nil {
		return m, nil // the run is over: its last progress no longer matters
	}
	m.run.frame(msg)
	return m, m.nextFrame()
}
