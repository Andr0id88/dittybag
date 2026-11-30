package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/Andr0id88/kgear/internal/config"
	"github.com/Andr0id88/kgear/internal/doctor"
)

// Home is the first tab: what kgear manages at a glance (the cards) and
// what needs doing (the next steps). It only reads what the model already
// knows: the draft, the state, the cached apply counts, the doctor runs,
// cron, the last sync and the takeover hint. It starts nothing itself.

// maxSteps is how many next steps Home lists.
const maxSteps = 5

// stepKind is where a next step comes from; the order is the list order.
type stepKind int

const (
	stepApply    stepKind = iota // changes not applied yet
	stepErrors                   // items the plan can't apply
	stepUpdates                  // newer releases on the CLIs tab
	stepTakeover                 // old copies shadow managed tools
	stepHealth                   // checks that need a look
	stepCron                     // cron is off while tools are managed
	stepFirstRun                 // the first run is not applied yet
)

// homeStep is one line of the next steps: a glyph, a sentence, its key
// (enter, which goes to the exact place; s for pending changes, which does
// the same), and what enter does (for the key bar).
type homeStep struct {
	kind  stepKind
	glyph cell
	text  string
	key   string
	label string
}

// homeCard is one summary card: a title, a value (glyph first, so it does
// not rely on colour) in its tone, a detail line, and the card's words in
// the one-line summary of small windows.
type homeCard struct {
	title, value, detail string
	tone                 tone
	short                string
}

// managedCount is what the draft manages across kinds.
func (m Model) managedCount() int { return configCount(m.draft) }

// configCount is what c manages across kinds.
func configCount(c *config.Config) int {
	return len(c.CLIs) + len(c.Krew.Plugins) + len(c.Helm.Repos) + len(c.Helm.Plugins)
}

// sessionChanges counts the items this session changed and did not apply:
// a different selection than the one saved, or a removal still waiting.
func (m Model) sessionChanges() int {
	keys := map[itemKey]bool{}
	for _, c := range []*config.Config{m.saved, m.draft} {
		for n := range c.CLIs {
			keys[itemKey{kindCLI, n}] = true
		}
		for _, n := range c.Krew.Plugins {
			keys[itemKey{kindKrew, n}] = true
		}
		for n := range c.Helm.Repos {
			keys[itemKey{kindRepo, n}] = true
		}
		for n := range c.Helm.Plugins {
			keys[itemKey{kindPlugin, n}] = true
		}
	}
	n := 0
	if m.saved.Krew.Enabled != m.draft.Krew.Enabled {
		n++
	}
	for k := range keys {
		if m.changed(k) {
			n++
		}
	}
	for k := range m.unticked {
		if !keys[k] && m.removing(k) {
			n++
		}
	}
	return n
}

// updateRows are the CLIs rows with a newer release, in table order.
func (m Model) updateRows() []row {
	if m.st == nil {
		return nil
	}
	var out []row
	for _, r := range m.rows(tabCLIs) {
		if i := statusCell(r.key.kind); i < len(r.cells) && r.span.text == "" && r.cells[i].mark == markUpdate {
			out = append(out, r)
		}
	}
	return out
}

// lookupFailed reports whether a ticked CLI could not be checked: its
// releases could not be looked up or its install could not be probed.
// Then nothing can be said about its updates.
func (m Model) lookupFailed() bool {
	if m.st == nil {
		return false
	}
	for name := range m.draft.CLIs {
		if cs := m.st.CLIs[name]; cs.Err != nil || cs.AvailableErr != nil {
			return true
		}
	}
	return false
}

// attention counts the checks that are not OK (UNREACHABLE included, as
// on the Health tab's badge) and whether one failed.
func (m Model) attention() (n int, failed bool) {
	for _, c := range m.health.checks() {
		if c.Status != doctor.OK {
			n++
			failed = failed || c.Status == doctor.FAIL
		}
	}
	return n, failed
}

// clusterUnchecked reports whether cluster checks apply but have not
// answered this session.
func (m Model) clusterUnchecked() bool {
	return len(m.clusterPending()) > 0 && !m.health.cluster.done
}

// homeSteps are the next steps, from the cache when it is current.
func (m Model) homeSteps() []homeStep {
	if m.stepsOK {
		return m.stepsBuf
	}
	return m.computeSteps()
}

// cacheSteps stores Home's steps for the render, once per update, and
// disarms a click when the steps changed since prev (a second click must
// not act on a step that took another's line). Off Home nothing is kept.
func (m *Model) cacheSteps(prev []homeStep) {
	if m.tab != tabHome {
		m.stepsBuf, m.stepsOK = nil, false
		return
	}
	m.stepsBuf, m.stepsOK = m.computeSteps(), true
	if !sameKinds(prev, m.stepsBuf) {
		m.homeArmed = false
	}
	m.homeCursor = max(0, min(m.homeCursor, len(m.stepsBuf)-1))
}

func sameKinds(a, b []homeStep) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].kind != b[i].kind {
			return false
		}
	}
	return true
}

// computeSteps are the next steps, in the order of the sources, at most
// maxSteps.
func (m Model) computeSteps() []homeStep {
	var out []homeStep
	c := m.cachedCounts()
	if c.ok && !c.checking {
		n := c.install + c.update + c.remove
		switch {
		case n > 0:
			text := plural(n, "change", "changes") + " ready to apply"
			if c.remove > 0 {
				text += fmt.Sprintf(" (%s)", plural(c.remove, "removal", "removals"))
			}
			out = append(out, homeStep{stepApply, cell{text: "+", tone: toneAccent}, text + "; nothing changes until you confirm", "s", "review"})
		case m.dirty():
			out = append(out, homeStep{stepApply, cell{text: "+", tone: toneAccent}, "Your selection is not saved yet", "s", "review"})
		}
		if c.errs > 0 {
			out = append(out, homeStep{stepErrors, cell{text: "!", tone: toneErr},
				plural(c.errs, "item", "items") + " can't be applied", "enter", "show errors"})
		}
	}
	if n := len(m.updateRows()); n > 0 {
		text := plural(n, "update", "updates") + " available on the CLIs tab"
		out = append(out, homeStep{stepUpdates, cell{text: "↑", tone: toneWarn}, text, "enter", "show updates"})
	}
	if m.tkHintKnown {
		var text string
		switch h := m.tkHint; {
		case h.copies == 1:
			text = "1 old copy shadows a managed tool"
		case h.copies > 1:
			text = fmt.Sprintf("%d old copies shadow managed tools", h.copies)
		case h.path:
			text = "Managed tools are not first on PATH"
		}
		if text != "" {
			out = append(out, homeStep{stepTakeover, cell{text: "!", tone: toneWarn}, text + "; see how to fix it", "enter", "show commands"})
		}
	}
	if m.d.Doctor != nil {
		h := m.health
		health := func(g cell, text string) {
			out = append(out, homeStep{stepHealth, g, text, "enter", "open Health"})
		}
		n, failed := m.attention()
		switch {
		case h.local.err != nil:
			health(cell{text: "✗", tone: toneErr}, "Health checks could not run")
		case n > 0 && failed:
			health(cell{text: "✗", tone: toneErr}, plural(n, "health check needs", "health checks need")+" attention")
		case n > 0:
			health(cell{text: "!", tone: toneWarn}, plural(n, "health check needs", "health checks need")+" attention")
		case h.cluster.err != nil && !h.cluster.loading:
			health(cell{text: "!", tone: toneWarn}, "Cluster checks could not run")
		}
	}
	// Only once a config is saved: until then a weekday sync would exit 2.
	if m.cron == cronOff && !m.d.FirstRun && configCount(m.saved) > 0 {
		out = append(out, homeStep{stepCron, cell{text: "○", tone: toneDim},
			"Cron is off: tools update only when you run kgear", "enter", "go to cron"})
	}
	if m.d.FirstRun {
		out = append(out, homeStep{stepFirstRun, cell{text: "+", tone: toneAccent},
			"Nothing saved yet: press s to apply or w to keep your selection", "enter", "go to CLIs"})
	}
	if len(out) > maxSteps {
		out = out[:maxSteps]
	}
	return out
}

// homeQuiet is Home's line when there is no step: "Everything is in
// place." only when that is true (local checks passed, nothing pending,
// no update, no error, every lookup answered, the last sync clean, the
// crontab read, the old copies counted, cluster checks run or not
// applying); else what is known so far.
func (m Model) homeQuiet() (cell, string) {
	c := m.cachedCounts()
	h := m.health
	switch {
	case m.st == nil || m.loading || !c.ok || c.checking || !m.tkHintKnown ||
		(m.d.Doctor != nil && (!h.local.done || h.local.loading)):
		return cell{text: m.spin.View(), tone: toneDim}, "Checking…"
	case m.d.Doctor == nil:
		return cell{text: "·", tone: toneDim}, "Nothing to apply. Health checks are not available here."
	case m.managedCount() == 0:
		return cell{text: "·", tone: toneDim}, "Nothing is managed yet: tick tools on the CLIs tab."
	case m.lookupFailed():
		return cell{text: "?", tone: toneWarn}, "Some tools could not be checked (see the CLIs tab)."
	case m.lastSyncErr != nil:
		return cell{text: "!", tone: toneWarn}, "The last sync summary could not be read (see Health)."
	case m.lastSync != nil && m.lastSync.Failures > 0:
		return cell{text: "!", tone: toneWarn}, fmt.Sprintf("Last sync had %s (see Health).", plural(m.lastSync.Failures, "failure", "failures"))
	case m.cron == cronUnknown:
		return cell{text: "?", tone: toneWarn}, "The crontab could not be read; r reads it again."
	case m.clusterUnchecked() && h.cluster.loading:
		return cell{text: "✓", tone: toneOK}, "Local checks passed. Cluster checks are running."
	case m.clusterUnchecked():
		return cell{text: "✓", tone: toneOK}, "Local checks passed. Cluster checks have not run (open Health)."
	}
	return cell{text: "✓", tone: toneOK}, "Everything is in place."
}

// homeCards are the five summary cards.
func (m Model) homeCards() []homeCard {
	return []homeCard{m.toolsCard(), m.updatesCard(), m.healthCard(), m.cronCard(), m.syncCard()}
}

func (m Model) toolsCard() homeCard {
	n := m.managedCount()
	c := homeCard{title: "Tools", value: fmt.Sprint(n), tone: toneAccent, short: fmt.Sprintf("Tools %d", n)}
	d := m.draft
	switch ch := m.sessionChanges(); {
	case m.d.FirstRun:
		c.detail = "not applied yet"
	case ch > 0:
		c.detail = plural(ch, "change", "changes") + " not applied"
	default:
		var parts []string
		for _, k := range []struct {
			n         int
			one, many string
		}{
			{len(d.CLIs), "CLI", "CLIs"}, {len(d.Krew.Plugins), "krew", "krew"},
			{len(d.Helm.Repos) + len(d.Helm.Plugins), "helm", "helm"},
		} {
			if k.n > 0 {
				parts = append(parts, count(k.n, k.one, k.many))
			}
		}
		c.detail = strings.Join(parts, ", ")
		if n == 0 {
			c.detail = "nothing ticked"
		}
	}
	return c
}

func (m Model) updatesCard() homeCard {
	if m.st == nil {
		return homeCard{title: "Updates", value: "…", detail: "checking versions", tone: toneDim, short: "Updates …"}
	}
	rows := m.updateRows()
	switch {
	case len(rows) == 0 && m.lookupFailed():
		return homeCard{title: "Updates", value: "? unknown", detail: "some tools could not be checked", tone: toneWarn, short: "Updates ?"}
	case len(rows) == 0:
		return homeCard{title: "Updates", value: "✓ 0", detail: "all up to date", tone: toneOK, short: "Updates 0"}
	}
	detail := "s applies them"
	for _, r := range rows {
		if m.bump(r.name).changed {
			detail = "U, then s"
			break
		}
	}
	return homeCard{title: "Updates", value: fmt.Sprintf("↑ %d", len(rows)), detail: detail, tone: toneWarn,
		short: fmt.Sprintf("Updates %d", len(rows))}
}

func (m Model) healthCard() homeCard {
	c := homeCard{title: "Health"}
	h := m.health
	n, failed := m.attention()
	switch {
	case m.d.Doctor == nil:
		c.value, c.detail, c.tone = "n/a", "not available", toneDim
	case h.local.err != nil:
		c.value, c.detail, c.tone = "! error", "checks did not run", toneErr
	case !h.local.done:
		c.value, c.detail, c.tone = "…", "running checks", toneDim
	case n > 0:
		c.value, c.detail, c.tone = fmt.Sprintf("! %d", n), "need attention", toneWarn
		if failed {
			c.tone = toneErr
		}
	case h.cluster.err != nil && !h.cluster.loading:
		c.value, c.detail, c.tone = "! cluster", "cluster checks failed", toneWarn
	case m.clusterUnchecked() && h.cluster.loading:
		c.value, c.detail, c.tone = "✓ local ok", "asking the cluster…", toneOK
	case m.clusterUnchecked():
		c.value, c.detail, c.tone = "✓ local ok", "cluster not checked", toneOK
	default:
		c.value, c.detail, c.tone = "✓ ok", "all checks pass", toneOK
	}
	c.short = "Health " + strings.TrimLeft(c.value, "✓ ")
	if n > 0 && !strings.HasPrefix(c.value, "! error") && m.d.Doctor != nil && h.local.err == nil && h.local.done {
		c.short = fmt.Sprintf("Health %d to check", n)
	}
	return c
}

// cronWords says kgear's own schedule in words; any other stays as is.
func cronWords(sched string) string {
	if sched == "10 11 * * 1-5" {
		return "weekdays at 11:10"
	}
	return sched
}

func (m Model) cronCard() homeCard {
	c := homeCard{title: "Cron"}
	switch m.cron {
	case cronOn:
		line := ""
		if len(m.cronEntries) > 0 {
			line = m.cronEntries[0]
		}
		c.value, c.detail, c.tone = "✓ on", cronWords(cronSchedule(line)), toneOK
	case cronOff:
		c.value, c.detail, c.tone = "○ off", "sync runs by hand", toneDim
	case cronUnknown:
		c.value, c.detail, c.tone = "? unknown", "crontab unreadable", toneWarn
	case cronAbsent:
		c.value, c.detail, c.tone = "n/a", "no crontab here", toneDim
	default:
		c.value, c.detail, c.tone = "…", "reading the crontab", toneDim
	}
	if a := m.draft.MinAge; a > 0 && (m.cron == cronOn || m.cron == cronOff) {
		c.detail += " · waits " + a.String() + " for new releases"
		c.detail = strings.TrimPrefix(c.detail, " · ")
	}
	c.short = "Cron " + strings.TrimLeft(c.value, "✓○? ")
	return c
}

func (m Model) syncCard() homeCard {
	c := homeCard{title: "Last sync"}
	switch s := m.lastSync; {
	case m.lastSyncErr != nil:
		c.value, c.detail, c.tone = "! unreadable", "summary unreadable", toneWarn
	case s == nil:
		c.value, c.detail, c.tone = "never", "no sync yet", toneDim
	case s.Failures > 0:
		c.value, c.detail, c.tone = "! "+ago(m.now().Sub(s.At)), fmt.Sprintf("%d failed", s.Failures), toneWarn
	default:
		c.value, c.tone = ago(m.now().Sub(s.At)), toneOK
		c.detail = plural(s.Changes, "change", "changes")
		if s.Changes == 0 {
			c.detail = "nothing changed"
		}
	}
	c.short = "Sync " + strings.TrimLeft(c.value, "! ")
	return c
}

// Card geometry.
const (
	cardMinW = 24 // a card's narrowest width
	cardGap  = 1  // columns between cards
	cardH    = 5  // border, title, value, detail, border
)

// homeGeom is where Home draws in a body w by h.
type homeGeom struct {
	compact bool // the cards are one summary line (or two)
	perRow  int  // cards per row
	cardW   int
	spare   int // columns left over, one each to the first cards of a row
	top     int // blank lines above the cards
	cardsH  int // lines of the cards or the summary
	gap     int // blank lines between them and the steps
	stepsY  int // the first step's line in the body
	shown   int // steps drawn
}

// cardsPerRow is how many cards share a row at width w: all five when
// each gets cardMinW, else three, two or one.
func cardsPerRow(w int) int {
	for _, n := range []int{5, 3, 2} {
		if n*cardMinW+(n-1)*cardGap <= w {
			return n
		}
	}
	return 1
}

// homeGeometry lays Home out: the cards when they fit with the steps
// below them, else the one-line summary.
func (m Model) homeGeometry(w, h int, steps int) homeGeom {
	block := 1 + max(steps, 2) // the title rule and the steps (or the quiet line and last sync)
	g := homeGeom{perRow: cardsPerRow(w)}
	g.cardW = (w - (g.perRow-1)*cardGap) / g.perRow
	g.spare = w - g.perRow*g.cardW - (g.perRow-1)*cardGap
	rows := (5 + g.perRow - 1) / g.perRow
	g.cardsH = rows * cardH
	if g.cardsH+1+block > h {
		g.compact = true
		g.cardsH = len(m.compactSummary(w))
	}
	if g.cardsH+1+block <= h {
		g.gap = 1
	}
	if g.cardsH+g.gap+block+1 <= h {
		g.top = 1
	}
	g.stepsY = g.top + g.cardsH + g.gap + 1
	g.shown = max(0, min(steps, h-g.stepsY))
	return g
}

// compactSummary is the cards as words, wrapped to w: "Tools 12 · Updates
// 2 · Health ok · Cron off · Sync 2h ago".
func (m Model) compactSummary(w int) []string {
	s := m.sty
	var lines []string
	cur, cw := " ", 1
	for i, c := range m.homeCards() {
		title, value, _ := strings.Cut(c.short, " ")
		piece := s.dim.Render(title+" ") + s.tone(c.tone).Bold(true).Render(value)
		pw := lipgloss.Width(title + " " + value)
		sep := s.faint.Render(" · ")
		if i > 0 && cw+3+pw > w {
			lines = append(lines, cur)
			cur, cw = " ", 1
		} else if i > 0 {
			cur += sep
			cw += 3
		}
		cur += piece
		cw += pw
	}
	return append(lines, cur)
}

// homeLines draws Home in w by h.
func (m Model) homeLines(w, h int) []string {
	s := m.sty
	steps := m.homeSteps()
	g := m.homeGeometry(w, h, len(steps))
	out := make([]string, g.top)
	if g.compact {
		out = append(out, m.compactSummary(w)...)
	} else {
		cards := m.homeCards()
		for i := 0; i < len(cards); i += g.perRow {
			row := cards[i:min(len(cards), i+g.perRow)]
			for l := range cardH {
				var b strings.Builder
				for j, c := range row {
					if j > 0 {
						b.WriteString(strings.Repeat(" ", cardGap))
					}
					cw := g.cardW
					if j < g.spare {
						cw++
					}
					b.WriteString(m.cardLine(c, l, cw))
				}
				out = append(out, b.String())
			}
		}
	}
	out = append(out, make([]string, g.gap)...)
	title := s.section.Render("NEXT STEPS")
	if len(steps) > 0 {
		title += " " + s.faint.Render(fmt.Sprint(len(steps)))
	}
	out = append(out, m.ruleTitle(1, title, w))
	if len(steps) == 0 {
		g, text := m.homeQuiet()
		gs := s.tone(g.tone)
		ts := s.text
		if g.tone == toneOK {
			gs, ts = gs.Bold(true), s.ok.Bold(true)
		}
		out = append(out, "  "+gs.Render(g.text)+" "+ts.Render(truncate(text, max(1, w-4))))
		last, lt := m.lastSyncText()
		out = append(out, "    "+s.tone(lt).Render(truncate(last, max(1, w-4))))
		return out
	}
	sel := min(m.homeCursor, len(steps)-1)
	for i, st := range steps[:g.shown] {
		out = append(out, m.stepLine(st, i == sel, w))
	}
	return out
}

// cardLine is line l (0 to cardH-1) of card c, w cells wide.
func (m Model) cardLine(c homeCard, l, w int) string {
	s := m.sty
	b := s.rule
	iw := max(1, w-4)
	switch l {
	case 0:
		return b.Render("╭" + strings.Repeat("─", max(0, w-2)) + "╮")
	case cardH - 1:
		return b.Render("╰" + strings.Repeat("─", max(0, w-2)) + "╯")
	}
	var text string
	switch l {
	case 1:
		text = s.dim.Render(truncate(c.title, iw))
	case 2:
		text = s.tone(c.tone).Bold(true).Render(truncate(c.value, iw))
	case 3:
		text = s.dim.Render(truncate(c.detail, iw))
	}
	return b.Render("│") + " " + fit(text, iw) + " " + b.Render("│")
}

// stepLine is one next step w cells wide: the cursor bar when selected,
// the glyph, the sentence, and the key right-aligned.
func (m Model) stepLine(st homeStep, sel bool, w int) string {
	s := m.sty
	p := &painter{sel: sel, sty: s}
	if sel {
		p.bar(s.cursorBar)
	} else {
		p.add(s.text, " ")
	}
	p.add(s.text, " ")
	gs := s.tone(st.glyph.tone)
	if st.glyph.tone != toneFaint && st.glyph.tone != toneDim {
		gs = gs.Bold(true)
	}
	p.add(gs, st.glyph.text)
	p.add(s.text, " ")
	// The selected step's key is a badge; the others' keys sit quietly in
	// the same cells, so the column does not read as a solid bar.
	badge := s.keyBadge(st.key, false)
	if !sel && !s.th.bracketKeys {
		badge = s.dim.Render(" " + st.key + " ")
	}
	bw := lipgloss.Width(badge)
	ts := s.text
	if sel {
		ts = s.bold
	}
	p.add(ts, truncate(st.text, max(1, w-p.w-bw-3)))
	p.add(lipgloss.NewStyle(), strings.Repeat(" ", max(1, w-p.w-bw-1)))
	tail := " "
	if sel {
		tail = s.onSel(lipgloss.NewStyle()).Render(" ")
	}
	return p.b.String() + badge + tail
}

// homeKey handles the keys Home treats differently: j/k move over the
// steps, enter acts, and the row keys do nothing (there are no rows). ok
// is false for the keys that work as on every tab.
func (m Model) homeKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd, bool) {
	steps := m.homeSteps()
	n := len(steps)
	c := max(0, min(m.homeCursor, n-1))
	switch msg.String() {
	case "down", "j":
		m.homeCursor = max(0, min(n-1, c+1))
	case "up", "k":
		m.homeCursor = max(0, c-1)
	case "home", "g":
		m.homeCursor = 0
	case "end", "G":
		m.homeCursor = max(0, n-1)
	case "enter":
		if n == 0 {
			return m, nil, true
		}
		m.homeCursor = c
		nm, cmd := m.homeAct(steps[c].kind)
		return nm, cmd, true
	case "space", "x", "a", "p", "u", "U", "A", "N", "/", "i", "v", "c", "o", "esc",
		"pgdown", "pgup", "ctrl+d", "ctrl+u":
	default:
		return m, nil, false
	}
	return m, nil, true
}

// homeAct does what a step says: it opens the confirm screen (which still
// asks) or the takeover commands, or goes to the tab and row it names.
// Nothing is applied here.
func (m Model) homeAct(k stepKind) (tea.Model, tea.Cmd) {
	switch k {
	case stepApply:
		return m.startApply()
	case stepErrors:
		tab, key := m.errorTarget()
		return m.jump(tab, key)
	case stepUpdates:
		var key *itemKey
		if rows := m.updateRows(); len(rows) > 0 {
			key = &rows[0].key
		}
		return m.jump(tabCLIs, key)
	case stepTakeover:
		return m.openTakeover(modeBrowse)
	case stepHealth:
		return m.jump(tabHealth, m.healthTarget())
	case stepCron:
		return m.jump(tabHealth, &itemKey{kindCron, "cron"})
	}
	return m.jump(tabCLIs, nil)
}

// jump goes to tab and puts the cursor on key's row when it has one,
// clearing a filter that hides it.
func (m Model) jump(tab int, key *itemKey) (tea.Model, tea.Cmd) {
	m.tab = tab
	if key != nil {
		find := func() bool {
			for i, r := range m.filtered(tab) {
				if r.key == *key {
					m.cursor[tab] = i
					return true
				}
			}
			return false
		}
		if !find() && m.filter[tab] != "" {
			m.filter[tab] = ""
			find()
		}
	}
	m.scroll()
	return m, nil
}

// errorTarget is the first row the plan can't apply: a ticked row in
// trouble, else any, else the tab whose state could not be read.
func (m Model) errorTarget() (int, *itemKey) {
	var any *itemKey
	anyTab := -1
	for _, tab := range []int{tabCLIs, tabKrew, tabRepos, tabPlugins} {
		for _, r := range m.rows(tab) {
			i := statusCell(r.key.kind)
			if i < 0 || i >= len(r.cells) || r.cells[i].mark != markAlert {
				continue
			}
			if r.ticked {
				k := r.key
				return tab, &k
			}
			if any == nil {
				k := r.key
				any, anyTab = &k, tab
			}
		}
	}
	switch {
	case any != nil:
		return anyTab, any
	case m.st != nil && m.st.KrewErr != nil:
		return tabKrew, nil
	case m.st != nil && m.st.HelmErr != nil:
		return tabRepos, nil
	}
	return tabCLIs, nil
}

// healthTarget is the first Health row whose check is not OK.
func (m Model) healthTarget() *itemKey {
	for _, r := range m.rows(tabHealth) {
		if c, ok := m.check(r); ok && c.Status != doctor.OK {
			k := r.key
			return &k
		}
	}
	return nil
}

// homeKeys are the key bar on Home.
func (m Model) homeKeys() []keyItem {
	var out []keyItem
	steps := m.homeSteps()
	dirty := m.dirty()
	if n := len(steps); n > 0 {
		out = append(out, keyItem{"enter", steps[max(0, min(m.homeCursor, n-1))].label, !dirty})
		if n > 1 {
			out = append(out, keyItem{"j/k", "move", false})
		}
	}
	inst, upd, rm, errs, known := m.applyCounts()
	switch {
	case dirty:
		out = append(out, keyItem{"s", "apply", true})
	case known && inst+upd+rm+errs > 0:
		out = append(out, keyItem{"s", "apply", false})
	}
	if len(m.undo) > 0 {
		out = append(out, keyItem{"ctrl+z", "undo", false})
	}
	return append(out, keyItem{"r", "recheck", false}, keyItem{"tab", "next tab", false}, keyItem{"q", "quit", false})
}

// homePrio is browsePrio for Home.
var homePrio = map[string]int{"enter": 1, "s": 1, "j/k": 3, "ctrl+z": 4, "r": 6, "tab": 8, "q": 9}

// homeClick is a click on Home's steps: the first selects a step, a
// second on the same step acts.
func (m Model) homeClick(l layout, x, y int) (tea.Model, tea.Cmd) {
	rs := l.rows
	if x < rs.x || x >= rs.x+rs.w || y < rs.y || y >= rs.y+rs.h {
		m.homeArmed = false
		return m, nil
	}
	i := y - rs.y
	steps := m.homeSteps()
	if i >= len(steps) {
		return m, nil
	}
	if m.homeArmed && m.homeCursor == i && m.homeArmedKind == steps[i].kind {
		m.homeArmed = false
		return m.homeAct(steps[i].kind)
	}
	m.homeCursor, m.homeArmed, m.homeArmedKind = i, true, steps[i].kind
	return m, nil
}
