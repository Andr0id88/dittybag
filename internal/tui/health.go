package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/Andr0id88/kgear/internal/cron"
	"github.com/Andr0id88/kgear/internal/doctor"
)

// doctorRun is one kind of doctor run: the local checks, or the cluster
// checks (kube-skew, talos-skew), which only run on the Health tab.
type doctorRun struct {
	checks  []doctor.Check
	err     error
	loading bool
	done    bool // a run of this kind succeeded this session
	seq     int  // the run whose result is applied; older ones are dropped
	cancel  context.CancelFunc
}

// health is what the Health tab knows about the doctor runs.
type health struct {
	local, cluster doctorRun
	// clusterAsked is set once the cluster checks were started: on the
	// first visit to the Health tab, then only by r there.
	clusterAsked bool
}

// checks are the local checks followed by the cluster ones; a local run
// never discards cluster results.
func (h health) checks() []doctor.Check {
	var out []doctor.Check
	for _, c := range h.local.checks {
		if !doctor.IsCluster(c.Name) {
			out = append(out, c)
		}
	}
	for _, c := range h.cluster.checks {
		if doctor.IsCluster(c.Name) {
			out = append(out, c)
		}
	}
	return out
}

func (h health) loading() bool { return h.local.loading || h.cluster.loading }

func (h health) err() error {
	if h.local.err != nil {
		return h.local.err
	}
	return h.cluster.err
}

// doctorMsg is the outcome of one doctor run.
type doctorMsg struct {
	cluster bool
	seq     int
	checks  []doctor.Check
	err     error
}

// errNoChecks is a local run that returned nothing: shown as an error,
// never as an empty list.
var errNoChecks = errors.New("doctor returned no checks")

// run is the state of the local or the cluster runs.
func (h *health) run(cluster bool) *doctorRun {
	if cluster {
		return &h.cluster
	}
	return &h.local
}

// runDoctor starts a local or a cluster run and cancels the one of the
// same kind still going, so repeated r never stacks probes. Cluster
// checks keep their own timeouts.
func (m Model) runDoctor(cluster bool) (Model, tea.Cmd) {
	doc := m.d.Doctor
	if doc == nil {
		return m, nil
	}
	if cluster {
		m.health.clusterAsked = true
	}
	r := m.health.run(cluster)
	if r.cancel != nil {
		r.cancel()
	}
	ctx, cancel := context.WithCancel(m.ctx)
	r.seq++
	r.loading, r.cancel = true, cancel
	seq, scope := r.seq, doctor.Local
	if cluster {
		scope = doctor.Cluster
	}
	return m, tea.Batch(m.spin.Tick, func() tea.Msg {
		checks, err := doc(ctx, scope)
		return doctorMsg{cluster: cluster, seq: seq, checks: checks, err: err}
	})
}

// gotDoctor applies the result of the newest run of its kind.
func (m Model) gotDoctor(msg doctorMsg) (tea.Model, tea.Cmd) {
	r := m.health.run(msg.cluster)
	if msg.seq != r.seq {
		return m, nil // a newer run is on its way
	}
	restore := m.holdCursor()
	if r.cancel != nil {
		r.cancel() // release the context
	}
	r.loading, r.cancel = false, nil
	r.err = msg.err
	if msg.err == nil && len(msg.checks) == 0 && !msg.cluster {
		r.err = errNoChecks
	}
	if r.err == nil {
		r.checks, r.done = msg.checks, true
	} else if !msg.cluster {
		r.checks = nil
	}
	m.invalidate()
	restore()
	m.scroll()
	return m, nil
}

// healthDelay is how long the Health tab must stay open before the first
// cluster run starts: tabbing past it asks nothing.
const healthDelay = 500 * time.Millisecond

// healthDwellMsg says the Health tab may have been open for healthDelay.
type healthDwellMsg struct{ seq int }

// awaitHealth starts the timer of the first cluster run when the Health
// tab became the active one, and drops it when the tab is left. It runs
// after every update.
func (m *Model) awaitHealth() tea.Cmd {
	if m.tab != tabHealth || m.health.clusterAsked || m.d.Doctor == nil {
		m.healthWait = 0
		return nil
	}
	if m.healthWait != 0 {
		return nil // already waiting
	}
	m.healthSeq++
	seq := m.healthSeq
	m.healthWait = seq
	return tea.Tick(m.healthDelay, func(time.Time) tea.Msg { return healthDwellMsg{seq} })
}

// gotDwell starts the first cluster run once Health stayed open.
func (m Model) gotDwell(msg healthDwellMsg) (tea.Model, tea.Cmd) {
	if msg.seq != m.healthWait || m.tab != tabHealth || m.health.clusterAsked {
		return m, nil // the tab was left, or r already asked
	}
	m.healthWait = 0
	return m.runDoctor(true)
}

// recheckNow is what r checks: on the Health tab every check, local and
// cluster; elsewhere versions as before plus the local checks. The crontab
// is read again either way.
func (m Model) recheckNow() (tea.Model, tea.Cmd) {
	var cmds []tea.Cmd
	var c tea.Cmd
	if m.tab == tabHealth {
		m, c = m.runDoctor(true)
	} else {
		m, c = m.refresh()
	}
	cmds = append(cmds, c)
	m, c = m.runDoctor(false)
	m.tkHintSeq++ // a hint still on its way from before is older than this one
	return m, tea.Batch(append(cmds, c, m.loadCron(), m.loadTakeoverHint())...)
}

// clusterPending lists the cluster checks that would apply but have not
// run yet: kubectl managed or on this system, talosctl configured.
func (m Model) clusterPending() []string {
	if m.d.Doctor == nil || m.health.cluster.done {
		return nil
	}
	var out []string
	_, kube := m.saved.CLIs["kubectl"]
	if m.st != nil {
		cs := m.st.CLIs["kubectl"]
		kube = kube || cs.Active != nil || cs.System != nil
	}
	if kube {
		out = append(out, "kube-skew")
	}
	if _, ok := m.saved.CLIs["talosctl"]; ok {
		out = append(out, "talos-skew")
	}
	return out
}

// Health sections: the cron row (no header), then the checks to look at,
// then the ones that pass.
const (
	secCron = iota
	secAttention
	secPassing
	secPending // cluster checks not run yet
)

// statusRank orders checks: FAIL, WARN, UNREACHABLE, OK.
func statusRank(s doctor.Status) int {
	switch s {
	case doctor.FAIL:
		return 0
	case doctor.WARN:
		return 1
	case doctor.UNREACHABLE:
		return 2
	}
	return 3
}

// statusGlyph is a check's marker and tone.
func statusGlyph(s doctor.Status) cell {
	switch s {
	case doctor.OK:
		return cell{text: "✓", tone: toneOK}
	case doctor.WARN:
		return cell{text: "!", tone: toneWarn}
	case doctor.FAIL:
		return cell{text: "✗", tone: toneErr}
	}
	return cell{text: "?", tone: toneWarn}
}

func statusTone(s doctor.Status) tone { return statusGlyph(s).tone }

// cronCheck is the doctor's cron check of the last run, if any.
func (m Model) cronCheck() (doctor.Check, bool) {
	for _, c := range m.health.checks() {
		if c.Name == "cron" {
			return c, true
		}
	}
	return doctor.Check{}, false
}

// healthBadge is the number on the Health tab: checks that need a look
// (UNREACHABLE counts as a warning), "…" while running, "!" when a run
// failed, "" when none. Cluster checks not run yet do not count.
func (m Model) healthBadge() string {
	switch {
	case m.health.loading():
		return "…"
	case m.health.err() != nil:
		return "!"
	}
	n := 0
	for _, c := range m.health.checks() {
		if c.Status != doctor.OK {
			n++
		}
	}
	if n == 0 {
		return ""
	}
	return fmt.Sprint(n)
}

// cronSchedule is the five time fields of a crontab line.
func cronSchedule(line string) string {
	f := strings.Fields(line)
	if len(f) < 5 {
		return line
	}
	return strings.Join(f[:5], " ")
}

// healthRows are the cron row, then the doctor's checks worst first. The
// doctor's cron check is folded into the cron row.
func (m Model) healthRows() []row {
	out := []row{m.cronRow()}
	var checks []doctor.Check
	for _, c := range m.health.checks() {
		if c.Name != "cron" {
			checks = append(checks, c)
		}
	}
	slices.SortStableFunc(checks, func(a, b doctor.Check) int { return statusRank(a.Status) - statusRank(b.Status) })
	seen := map[string]int{}
	for _, c := range checks {
		name := c.Name
		if seen[name]++; seen[name] > 1 {
			name = fmt.Sprintf("%s (%d)", c.Name, seen[name])
		}
		sec := secAttention
		if c.Status == doctor.OK {
			sec = secPassing
		}
		desc := oneLine(c.Detail)
		if c.Fix != "" {
			desc = "fix: " + oneLine(c.Fix)
		}
		out = append(out, row{
			key: itemKey{kindCheck, name}, name: name, section: sec, desc: desc,
			glyph: statusGlyph(c.Status),
			cells: []cell{{text: string(c.Status), tone: statusTone(c.Status)}, {text: oneLine(c.Detail), tone: toneDim}},
		})
	}
	for _, name := range m.clusterPending() {
		detail := "not checked yet (press r here)"
		if m.health.cluster.loading {
			detail = "checking..."
		}
		out = append(out, row{
			key: itemKey{kindCheck, name}, name: name, section: secPending, desc: detail,
			glyph: cell{text: "○", tone: toneFaint},
			cells: []cell{{text: "-", tone: toneFaint}, {text: detail, tone: toneDim}},
		})
	}
	return out
}

// check is the doctor check behind a Health row.
func (m Model) check(r row) (doctor.Check, bool) {
	if r.key.kind == kindCron {
		return m.cronCheck()
	}
	seen := map[string]int{}
	for _, c := range m.health.checks() {
		if c.Name == "cron" {
			continue
		}
		name := c.Name
		if seen[name]++; seen[name] > 1 {
			name = fmt.Sprintf("%s (%d)", c.Name, seen[name])
		}
		if name == r.name {
			return c, true
		}
	}
	return doctor.Check{}, false
}

// cronRow is the first Health row: whether the crontab runs kgear sync.
func (m Model) cronRow() row {
	var st, detail cell
	glyph := cell{text: "○", tone: toneFaint}
	switch m.cron {
	case cronOn:
		line := ""
		if len(m.cronEntries) > 0 {
			line = m.cronEntries[0]
		}
		st = cell{text: "on (" + cronSchedule(line) + ")", short: "on", tone: toneOK}
		detail = cell{text: "enter removes the line", tone: toneDim}
		glyph = cell{text: "✓", tone: toneOK}
	case cronOff:
		st = cell{text: "off", tone: toneDim}
		detail = cell{text: "enter adds a weekday kgear sync", tone: toneDim}
	case cronUnknown:
		st = cell{text: "unknown", tone: toneWarn}
		detail = cell{text: "could not read the crontab; r reads it again", tone: toneWarn}
		glyph = cell{text: "?", tone: toneWarn}
	case cronAbsent:
		st = cell{text: "not available", tone: toneFaint}
		detail = cell{text: "no crontab on this system", tone: toneFaint}
	default:
		st = cell{text: "checking...", tone: toneDim}
	}
	desc := detail.text
	if c, ok := m.cronCheck(); ok {
		glyph = statusGlyph(c.Status)
		if c.Status != doctor.OK || m.cron == cronOn {
			detail = cell{text: oneLine(c.Detail), tone: statusTone(c.Status)}
			if c.Status == doctor.OK {
				detail.tone = toneDim
			}
		}
	}
	return row{
		key: itemKey{kindCron, "cron"}, name: "cron", section: secCron, desc: desc,
		glyph: glyph, cells: []cell{st, detail},
	}
}

// healthNotes are the lines above the Health table.
func (m Model) healthNotes(w int) []string {
	s := m.sty
	if m.d.Doctor == nil {
		return noteLines(s.dim, "health checks are not available", w)
	}
	h := m.health
	spin := func(t string) []string { return []string{"  " + m.spin.View() + " " + s.dim.Render(t)} }
	var out []string
	switch {
	case h.local.loading && !h.local.done:
		out = append(out, spin("running health checks...")...)
	case h.local.loading:
		out = append(out, spin("running the checks again...")...)
	case h.local.err != nil:
		out = append(out, noteLines(s.err, "health checks failed: "+oneLine(h.local.err.Error())+"; r runs them again", w)...)
	}
	switch {
	case h.cluster.loading && !h.local.loading:
		out = append(out, spin("asking the cluster...")...)
	case !h.cluster.loading && h.cluster.err != nil:
		out = append(out, noteLines(s.err, "cluster checks failed: "+oneLine(h.cluster.err.Error())+"; r runs them again", w)...)
	}
	return out
}

// healthDetails describes a Health row in w cells: its status, the full
// detail and the fix.
func (m Model) healthDetails(r row, w int) []string {
	s := m.sty
	out := []string{s.accentBold.Render(truncate(r.name, w)), ""}
	field := func(label string, st lipgloss.Style, value string) {
		out = append(out, detailField(s, w, label, st, value)...)
	}
	c, ok := m.check(r)
	if r.key.kind == kindCron {
		field("crontab", s.tone(r.cells[0].tone), r.cells[0].text)
		for _, l := range m.cronEntries {
			field("line", s.text, l)
		}
		if m.cron == cronOn {
			out = append(out, wrapLines(s.dim, "runs kgear sync on weekdays at 11:10", w, 2)...)
		}
	}
	if ok {
		field("status", s.tone(statusTone(c.Status)), string(c.Status))
		field("detail", s.text, oneLine(c.Detail))
		field("fix", s.accent, oneLine(c.Fix))
	} else if r.key.kind == kindCheck {
		out = append(out, s.dim.Render("not checked yet"))
	}
	var hints []string
	switch {
	case r.key.kind == kindCron && m.cron == cronOn:
		hints = append(hints, "enter removes the cron line")
	case r.key.kind == kindCron && m.cron == cronOff:
		hints = append(hints, "enter installs the cron line")
	case m.takeoverRow(r):
		hints = append(hints, "enter shows how to remove the old copies")
	}
	if ok && c.Fix != "" {
		hints = append(hints, "c copies the fix")
	} else if ok && c.Detail != "" {
		hints = append(hints, "c copies the detail")
	}
	if len(hints) > 0 {
		out = append(out, "")
		for _, h := range hints {
			out = append(out, wrapLines(s.dim, h, w, 2)...)
		}
	}
	return out
}

// takeoverName reports whether r is a check about old copies.
func takeoverName(r row) bool {
	return r.key.kind == kindCheck && (r.name == "shadowed" || r.name == "old-versioned")
}

// takeoverRow reports whether enter on r opens the takeover screen: an
// old-copies check that is not OK.
func (m Model) takeoverRow(r row) bool {
	if !takeoverName(r) {
		return false
	}
	c, found := m.check(r)
	return !found || c.Status != doctor.OK
}

// healthEnter is enter on the Health tab.
func (m Model) healthEnter() (tea.Model, tea.Cmd) {
	r, ok := m.currentRow()
	switch {
	case !ok:
		return m, nil
	case r.key.kind == kindCron:
		return m.openCron()
	case m.takeoverRow(r):
		return m.openTakeover(modeBrowse)
	case takeoverName(r):
		m.setStatus("nothing to take over", toneDim)
	}
	return m, nil
}

// healthCopy is c on a Health row: the fix, else the detail (the cron
// row's line when there is no check yet).
func (m Model) healthCopy(r row) (tea.Model, tea.Cmd) {
	c, ok := m.check(r)
	text := ""
	switch {
	case ok && c.Fix != "":
		text = c.Fix
	case r.key.kind == kindCron && len(m.cronEntries) > 0:
		text = m.cronEntries[0]
	case ok:
		text = c.Detail
	}
	if text == "" {
		m.setStatus("nothing to copy for "+r.name, toneDim)
		return m, nil
	}
	cmd := m.copyCmd(oneLine(text), "")
	return m, cmd
}

// cronAsk is the cron confirm screen.
type cronAsk struct {
	install bool
	bin     string   // what install runs
	line    string   // the line install adds
	lines   []string // the lines remove deletes
	refusal error    // why install cannot run; no question is asked
}

// cronDoneMsg is the outcome of a crontab change.
type cronDoneMsg struct {
	install bool
	err     error
}

// openCron is enter on the cron row: the confirm screen for installing or
// removing the line, or why that cannot be done.
func (m Model) openCron() (tea.Model, tea.Cmd) {
	switch {
	case m.cronBusy:
		m.setStatus("still updating the crontab", toneDim)
		return m, nil
	case m.cron == cronLoading:
		m.setStatus("still reading the crontab, try again in a moment", toneDim)
		return m, nil
	case m.cron == cronUnknown:
		m.setStatus("could not read the crontab; r reads it again", toneWarn)
		return m, nil
	case m.cron == cronAbsent || m.d.CronInstall == nil || m.d.CronRemove == nil:
		m.setStatus("there is no crontab to change on this system", toneDim)
		return m, nil
	case m.cron == cronOn:
		m.cronAsk = cronAsk{lines: slices.Clone(m.cronEntries)}
	case m.d.FirstRun:
		// Nothing is saved yet: a weekday sync would only fail for want
		// of a config.
		m.setStatus("apply or save first: sync needs a config", toneWarn)
		return m, nil
	default:
		m.cronAsk = cronAsk{install: true}
		bin, err := "", errors.New("the path of kgear is unknown")
		if m.d.CronBinary != nil {
			bin, err = m.d.CronBinary()
		}
		if err == nil && strings.ContainsAny(bin, "\n\r") {
			err = errors.New("the path of kgear contains a line break")
		}
		if err != nil {
			m.cronAsk.refusal = err
		} else {
			m.cronAsk.bin, m.cronAsk.line = bin, cron.Line(bin)
		}
	}
	m.mode = modeCron
	m.run.offset = 0
	return m, nil
}

// updateCron answers the cron confirm: only y changes the crontab.
func (m Model) updateCron(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "y", "Y":
		if m.cronAsk.refusal != nil {
			break
		}
		m.mode = modeBrowse
		m.cronBusy = true
		ask, ctx := m.cronAsk, m.ctx
		inst, rm := m.d.CronInstall, m.d.CronRemove
		if ask.install {
			m.setStatus("installing the cron line...", toneDim)
		} else {
			m.setStatus("removing the cron line...", toneDim)
		}
		return m, func() tea.Msg {
			if ask.install {
				return cronDoneMsg{install: true, err: inst(ctx, ask.bin)}
			}
			return cronDoneMsg{err: rm(ctx)}
		}
	case "down", "j", "up", "k", "pgdown", "pgup", "ctrl+d", "ctrl+u":
		m.scrollPage(msg.String(), len(m.cronScreen()))
		return m, nil
	}
	m.mode = modeBrowse
	return m, nil
}

// gotCronDone reports a crontab change and reads the crontab and the
// checks again so the header and the Health tab show the new state.
func (m Model) gotCronDone(msg cronDoneMsg) (tea.Model, tea.Cmd) {
	m.cronBusy = false
	switch {
	case msg.err != nil:
		m.setStatus("could not update the crontab: "+oneLine(msg.err.Error()), toneErr)
	case msg.install:
		m.setStatus("cron installed: kgear sync runs on weekdays at 11:10", toneOK)
	default:
		m.setStatus("cron line removed; sync now runs only when you start it", toneOK)
	}
	m, c := m.runDoctor(false)
	return m, tea.Batch(c, m.loadCron())
}

// cronScreen is the cron confirm screen, before scrolling.
func (m Model) cronScreen() []string {
	s := m.sty
	a := m.cronAsk
	w := m.inner().w
	code := func(l string) []string {
		var out []string
		for _, p := range strings.Split(lipgloss.Wrap(l, max(10, w-6), " /"), "\n") {
			out = append(out, "    "+s.accent.Render(strings.TrimRight(p, " ")))
		}
		return out
	}
	text := func(t string) []string { return noteLinesN(s.dim, t, w, 6) }
	if a.refusal != nil {
		out := []string{"  " + s.err.Bold(true).Render("Can't install the cron line"), ""}
		out = append(out, noteLinesN(s.err, oneLine(a.refusal.Error()), w, 8)...)
		return append(out, "", "  "+s.dim.Render("nothing was changed; any key goes back"))
	}
	if a.install {
		out := []string{"  " + s.bold.Render("Install the cron line"), ""}
		out = append(out, text("This line is added to your crontab:")...)
		out = append(out, "")
		out = append(out, code(a.line)...)
		out = append(out, "")
		return append(out, text("It runs kgear sync on weekdays at 11:10. Every other line of your crontab stays exactly as it is.")...)
	}
	out := []string{"  " + s.bold.Render("Remove the cron line"), ""}
	head := "This line is removed from your crontab:"
	if len(a.lines) > 1 {
		head = "These lines are removed from your crontab:"
	}
	out = append(out, text(head)...)
	out = append(out, "")
	for _, l := range a.lines {
		out = append(out, code(l)...)
	}
	out = append(out, "")
	return append(out, text("kgear sync then only runs when you start it. Every other line of your crontab stays exactly as it is.")...)
}
