// Package tui is dittybag's interactive screen: tabs of tools to tick, with
// every decision about what changes left to the planner.
package tui

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/Andr0id88/dittybag/internal/apply"
	"github.com/Andr0id88/dittybag/internal/catalog"
	"github.com/Andr0id88/dittybag/internal/config"
	"github.com/Andr0id88/dittybag/internal/krew"
	"github.com/Andr0id88/dittybag/internal/plan"
)

// Deps is what the TUI needs from the outside world.
type Deps struct {
	Config    *config.Config // as loaded, or as adopted on first run
	FirstRun  bool
	Adopted   []string // "cli:kubectl", "krew:neat", "helm-repo:x", "helm-plugin:y"
	Observe   func(ctx context.Context, cfg *config.Config) plan.State
	KrewIndex func(ctx context.Context) ([]krew.IndexEntry, error)
	Catalog   *catalog.Catalog
	// Apply runs a plan under the sync lock. The error is apply.ErrLocked or
	// a setup failure; per-action failures are in the Result.
	Apply      func(ctx context.Context, p plan.Plan, progress func(plan.Action, error)) (apply.Result, error)
	SaveConfig func(*config.Config) error
	LastSync   func() (*apply.Summary, error)
}

// mode is the screen the model is on.
type mode int

const (
	modeBrowse mode = iota
	modeFilter
	modeAdd
	modeQuit
	modeHelp
)

// Messages from the async loaders.
type (
	stateMsg struct {
		seq int
		st  plan.State
	}
	krewIndexMsg struct {
		entries []krew.IndexEntry
		err     error
	}
	lastSyncMsg struct {
		sum *apply.Summary
		err error
	}
)

// stash remembers the draft entry of an unticked item so re-ticking
// restores it.
type stash struct {
	clis    map[string]config.Policy
	repos   map[string]string
	plugins map[string]string
}

// Model is the Bubble Tea model.
type Model struct {
	d   Deps
	ctx context.Context
	now func() time.Time

	saved   *config.Config // what is on disk; first run: nothing
	initial *config.Config // the selection the session started with (row order)
	draft   *config.Config // the working selection

	adopted  map[itemKey]bool
	unticked map[itemKey]bool // unticked this session; removed on apply if installed
	stash    stash

	st          *plan.State // nil until the first Observe returns
	loading     bool
	obsSeq      int
	krewIdx     []krew.IndexEntry
	krewIdxErr  error
	krewIdxDone bool
	lastSync    *apply.Summary
	lastSyncErr error

	tab    int
	cursor [numTabs]int
	offset [numTabs]int
	filter [numTabs]string

	mode   mode
	input  textinput.Model // filter
	add    addForm
	status string
	tone   tone

	width, height int
	spin          spinner.Model
	sty           styles
}

// New builds the model. The config is copied; nothing is written until apply.
func New(d Deps) Model {
	cfg := d.Config
	if cfg == nil {
		cfg = &config.Config{Version: 1}
	}
	m := Model{
		d: d, ctx: context.Background(), now: time.Now,
		initial:  cloneConfig(cfg),
		draft:    cloneConfig(cfg),
		saved:    cloneConfig(cfg),
		adopted:  map[itemKey]bool{},
		unticked: map[itemKey]bool{},
		stash:    stash{clis: map[string]config.Policy{}, repos: map[string]string{}, plugins: map[string]string{}},
		loading:  true,
		width:    80, height: 24,
		sty:  newStyles(true),
		spin: spinner.New(spinner.WithSpinner(spinner.MiniDot)),
	}
	if d.FirstRun {
		m.saved = cloneConfig(&config.Config{Version: 1, BinDir: cfg.BinDir})
	}
	for _, a := range d.Adopted {
		prefix, name, _ := strings.Cut(a, ":")
		k, ok := map[string]kind{"cli": kindCLI, "krew": kindKrew, "helm-repo": kindRepo, "helm-plugin": kindPlugin}[prefix]
		if ok {
			m.adopted[itemKey{k, name}] = true
		}
	}
	m.input = textinput.New()
	m.input.Prompt = "/ "
	m.input.Placeholder = "filter"
	m.applyStyles()
	if d.KrewIndex == nil {
		m.krewIdxDone = true
	}
	return m
}

// cloneConfig deep-copies c with non-nil maps.
func cloneConfig(c *config.Config) *config.Config {
	out := &config.Config{Version: c.Version, BinDir: c.BinDir,
		CLIs: map[string]config.Policy{},
		Krew: config.KrewConfig{Plugins: slices.Clone(c.Krew.Plugins)},
		Helm: config.HelmConfig{Repos: map[string]string{}, Plugins: map[string]string{}},
	}
	for k, v := range c.CLIs {
		out.CLIs[k] = v
	}
	for k, v := range c.Helm.Repos {
		out.Helm.Repos[k] = v
	}
	for k, v := range c.Helm.Plugins {
		out.Helm.Plugins[k] = v
	}
	slices.Sort(out.Krew.Plugins)
	out.Krew.Plugins = slices.Compact(out.Krew.Plugins)
	return out
}

// Draft is the working selection.
func (m Model) Draft() *config.Config { return m.draft }

// Removals lists what was unticked this session and is installed (or whose
// state could not be read, so the planner reports it).
func (m Model) Removals() plan.Removals {
	var r plan.Removals
	for k := range m.unticked {
		if m.inDraft(k) || !m.installedOrUnknown(k) {
			continue
		}
		switch k.kind {
		case kindCLI:
			r.CLIs = append(r.CLIs, k.name)
		case kindKrew:
			r.KrewPlugins = append(r.KrewPlugins, k.name)
		case kindRepo:
			r.HelmRepos = append(r.HelmRepos, k.name)
		case kindPlugin:
			r.HelmPlugins = append(r.HelmPlugins, k.name)
		}
	}
	slices.Sort(r.CLIs)
	slices.Sort(r.KrewPlugins)
	slices.Sort(r.HelmRepos)
	slices.Sort(r.HelmPlugins)
	return r
}

func (m Model) inDraft(k itemKey) bool {
	var ok bool
	switch k.kind {
	case kindCLI:
		_, ok = m.draft.CLIs[k.name]
	case kindKrew:
		ok = slices.Contains(m.draft.Krew.Plugins, k.name)
	case kindRepo:
		_, ok = m.draft.Helm.Repos[k.name]
	case kindPlugin:
		_, ok = m.draft.Helm.Plugins[k.name]
	}
	return ok
}

func (m Model) installedOrUnknown(k itemKey) bool {
	st := m.st
	if st == nil {
		return true
	}
	var ok bool
	switch k.kind {
	case kindCLI:
		cs := st.CLIs[k.name]
		return cs.Err != nil || len(cs.Installed) > 0 || cs.Active != nil
	case kindKrew:
		if st.KrewErr != nil {
			return true
		}
		_, ok = st.KrewPlugins[k.name]
	case kindRepo:
		if st.HelmErr != nil {
			return true
		}
		_, ok = st.HelmRepos[k.name]
	case kindPlugin:
		if st.HelmErr != nil {
			return true
		}
		_, ok = st.HelmPlugins[k.name]
	}
	return ok
}

// dirty reports whether the draft differs from the saved config.
func (m Model) dirty() bool {
	return !reflect.DeepEqual(cloneConfig(m.saved), cloneConfig(m.draft))
}

// Init starts the async loads.
func (m Model) Init() tea.Cmd {
	return tea.Batch(tea.RequestBackgroundColor, m.spin.Tick, m.observe(), m.loadKrewIndex(), m.loadLastSync())
}

func (m Model) observe() tea.Cmd {
	obs, ctx, seq, cfg := m.d.Observe, m.ctx, m.obsSeq, cloneConfig(m.draft)
	if obs == nil {
		return nil
	}
	return func() tea.Msg { return stateMsg{seq: seq, st: obs(ctx, cfg)} }
}

func (m Model) loadKrewIndex() tea.Cmd {
	idx, ctx := m.d.KrewIndex, m.ctx
	if idx == nil {
		return nil
	}
	return func() tea.Msg {
		e, err := idx(ctx)
		return krewIndexMsg{entries: e, err: err}
	}
}

func (m Model) loadLastSync() tea.Cmd {
	ls := m.d.LastSync
	if ls == nil {
		return nil
	}
	return func() tea.Msg {
		s, err := ls()
		return lastSyncMsg{sum: s, err: err}
	}
}

// refresh re-observes the machine with the current draft.
func (m Model) refresh() (Model, tea.Cmd) {
	m.obsSeq++
	m.loading = true
	return m, tea.Batch(m.spin.Tick, m.observe())
}

func (m *Model) applyStyles() {
	m.input.SetStyles(textinput.DefaultStyles(m.sty.dark))
	m.spin.Style = m.sty.accent
	m.add.setStyles(m.sty)
}

// Update handles a message.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.input.SetWidth(max(10, m.width-4))
		m.add.setWidth(m.dialogWidth())
		m.scroll()
		return m, nil
	case tea.BackgroundColorMsg:
		m.sty = newStyles(msg.IsDark())
		m.applyStyles()
		return m, nil
	case stateMsg:
		if msg.seq != m.obsSeq {
			return m, nil // a newer observe is on its way
		}
		st := msg.st
		m.st, m.loading = &st, false
		m.scroll()
		return m, nil
	case krewIndexMsg:
		m.krewIdx, m.krewIdxErr, m.krewIdxDone = msg.entries, msg.err, true
		m.scroll()
		return m, nil
	case lastSyncMsg:
		m.lastSync, m.lastSyncErr = msg.sum, msg.err
		return m, nil
	case spinner.TickMsg:
		if !m.loading && m.krewIdxDone {
			return m, nil
		}
		var cmd tea.Cmd
		m.spin, cmd = m.spin.Update(msg)
		return m, cmd
	case tea.KeyPressMsg:
		if msg.String() == "ctrl+c" {
			return m, tea.Quit
		}
		switch m.mode {
		case modeQuit:
			if msg.String() == "y" || msg.String() == "Y" {
				return m, tea.Quit
			}
			m.mode = modeBrowse
			return m, nil
		case modeHelp:
			m.mode = modeBrowse
			return m, nil
		case modeFilter:
			return m.updateFilter(msg)
		case modeAdd:
			return m.updateAdd(msg)
		}
		return m.updateBrowse(msg)
	}
	switch m.mode { // cursor blinks and the like
	case modeAdd:
		return m.updateAdd(msg)
	case modeFilter:
		var cmd tea.Cmd
		m.input, cmd = m.input.Update(msg)
		return m, cmd
	}
	return m, nil
}

func (m Model) updateBrowse(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	m.status = ""
	switch msg.String() {
	case "q":
		if m.dirty() {
			m.mode = modeQuit
			return m, nil
		}
		return m, tea.Quit
	case "tab", "right", "l":
		m.tab = (m.tab + 1) % numTabs
	case "shift+tab", "left", "h":
		m.tab = (m.tab + numTabs - 1) % numTabs
	case "1", "2", "3", "4":
		m.tab = int(msg.String()[0] - '1')
	case "down", "j":
		m.move(1)
	case "up", "k":
		m.move(-1)
	case "pgdown", "ctrl+d":
		m.move(max(1, m.listHeight()-1))
	case "pgup", "ctrl+u":
		m.move(-max(1, m.listHeight()-1))
	case "home", "g":
		m.move(-1 << 30)
	case "end", "G":
		m.move(1 << 30)
	case "space", "x":
		m.toggle()
	case "p":
		return m.cyclePolicy()
	case "a":
		if m.tab == tabRepos || m.tab == tabPlugins {
			return m.openAdd()
		}
	case "/":
		m.mode = modeFilter
		m.input.SetValue(m.filter[m.tab])
		m.input.CursorEnd()
		return m, m.input.Focus()
	case "esc":
		m.filter[m.tab] = ""
		m.cursor[m.tab] = 0
	case "?":
		m.mode = modeHelp
	case "r":
		return m.refresh()
	case "s":
		return m.startApply()
	}
	m.scroll()
	return m, nil
}

// startApply is the entry point of the apply flow.
func (m Model) startApply() (tea.Model, tea.Cmd) {
	if m.st == nil {
		m.setStatus("still checking versions, try again in a moment", toneWarn)
		return m, nil
	}
	p := plan.Build(m.draft, *m.st, plan.Apply, m.Removals())
	if len(p.Actions)+len(p.Errors) == 0 && !m.dirty() {
		m.setStatus("nothing to apply", toneDim)
		return m, nil
	}
	m.setStatus(fmt.Sprintf("%d changes planned; the apply screen is not available yet", len(p.Actions)), toneWarn)
	return m, nil
}

func (m Model) updateFilter(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "enter":
		m.mode = modeBrowse
		m.input.Blur()
		return m, nil
	case "esc":
		m.mode = modeBrowse
		m.input.Blur()
		m.filter[m.tab] = ""
		m.scroll()
		return m, nil
	}
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	m.filter[m.tab] = m.input.Value()
	m.cursor[m.tab] = 0
	m.scroll()
	return m, cmd
}

func (m *Model) setStatus(s string, t tone) { m.status, m.tone = s, t }

// visibleRows are the current tab's rows after its filter.
func (m Model) visibleRows() []row { return m.filtered(m.tab) }

func (m Model) filtered(tab int) []row {
	rows := m.rows(tab)
	q := strings.ToLower(strings.TrimSpace(m.filter[tab]))
	if q == "" {
		return rows
	}
	var out []row
	for _, r := range rows {
		if strings.Contains(strings.ToLower(r.name), q) || strings.Contains(strings.ToLower(r.desc), q) {
			out = append(out, r)
		}
	}
	return out
}

func (m Model) currentRow() (row, bool) {
	rows := m.visibleRows()
	c := m.cursor[m.tab]
	if c < 0 || c >= len(rows) {
		return row{}, false
	}
	return rows[c], true
}

func (m *Model) move(n int) {
	rows := len(m.visibleRows())
	m.cursor[m.tab] = max(0, min(rows-1, m.cursor[m.tab]+n))
}

// scroll clamps the cursor and keeps it inside the visible window.
func (m *Model) scroll() {
	n := len(m.visibleRows())
	c := max(0, min(n-1, m.cursor[m.tab]))
	m.cursor[m.tab] = c
	h := max(1, m.listHeight())
	off := m.offset[m.tab]
	if c < off {
		off = c
	}
	if c >= off+h {
		off = c - h + 1
	}
	off = max(0, min(off, n-h))
	m.offset[m.tab] = off
}

// toggle ticks or unticks the row under the cursor.
func (m *Model) toggle() {
	r, ok := m.currentRow()
	if !ok {
		return
	}
	if r.ticked {
		m.untick(r.key)
		return
	}
	m.tick(r.key)
}

func (m *Model) untick(k itemKey) {
	d := m.draft
	switch k.kind {
	case kindCLI:
		m.stash.clis[k.name] = d.CLIs[k.name]
		delete(d.CLIs, k.name)
		if k.name == "helm" && len(d.Helm.Repos)+len(d.Helm.Plugins) > 0 {
			m.setStatus("helm repos and plugins need helm; they will fail on apply without it", toneWarn)
		}
		if k.name == "kubectl" && len(d.Krew.Plugins) > 0 {
			m.setStatus("krew plugins need kubectl; they will fail on apply without it", toneWarn)
		}
	case kindKrew:
		d.Krew.Plugins = slices.DeleteFunc(d.Krew.Plugins, func(s string) bool { return s == k.name })
	case kindRepo:
		m.stash.repos[k.name] = d.Helm.Repos[k.name]
		delete(d.Helm.Repos, k.name)
	case kindPlugin:
		m.stash.plugins[k.name] = d.Helm.Plugins[k.name]
		delete(d.Helm.Plugins, k.name)
	}
	m.unticked[k] = true
}

// tick adds k to the draft, restoring its earlier entry if it had one, and
// ticks what it depends on.
func (m *Model) tick(k itemKey) {
	d := m.draft
	delete(m.unticked, k)
	var note string
	switch k.kind {
	case kindCLI:
		pol, ok := m.stash.clis[k.name]
		if !ok {
			pol = config.Policy{Kind: config.TrackLatest}
		}
		d.CLIs[k.name] = pol
	case kindKrew:
		if !slices.Contains(d.Krew.Plugins, k.name) {
			d.Krew.Plugins = append(d.Krew.Plugins, k.name)
			slices.Sort(d.Krew.Plugins)
		}
		note = m.need("kubectl", "krew plugins")
	case kindRepo:
		d.Helm.Repos[k.name] = m.repoURL(k.name)
		note = m.need("helm", "helm repos")
	case kindPlugin:
		d.Helm.Plugins[k.name] = m.stash.plugins[k.name]
		note = m.need("helm", "helm plugins")
	}
	if note != "" {
		m.setStatus(note, toneAccent)
	}
}

// repoURL is the URL an unticked repo had: from this session, else helm's.
func (m Model) repoURL(name string) string {
	if u, ok := m.stash.repos[name]; ok {
		return u
	}
	if m.st != nil {
		return m.st.HelmRepos[name]
	}
	return ""
}

// need ticks the CLI a selection depends on and says so.
func (m *Model) need(cli, what string) string {
	if _, ok := m.draft.CLIs[cli]; ok {
		return ""
	}
	m.tick(itemKey{kindCLI, cli})
	return fmt.Sprintf("added %s, needed for %s", cli, what)
}

// cyclePolicy moves the CLI under the cursor to its next policy.
func (m Model) cyclePolicy() (tea.Model, tea.Cmd) {
	r, ok := m.currentRow()
	if !ok || r.key.kind != kindCLI {
		return m, nil
	}
	pol, ticked := m.draft.CLIs[r.name]
	if !ticked {
		m.setStatus("tick "+r.name+" first", toneDim)
		return m, nil
	}
	var cs plan.CLIState
	if m.st != nil {
		cs = m.st.CLIs[r.name]
	}
	next := pol.Next(cs.Active)
	if next == pol {
		m.setStatus(r.name+" has no active version to pin yet", toneDim)
		return m, nil
	}
	m.draft.CLIs[r.name] = next
	// A pinned tool's releases were never fetched; look them up now.
	if next.Kind != config.Pin && len(cs.Available) == 0 && m.st != nil && cs.Err == nil {
		return m.refresh()
	}
	return m, nil
}

// lastSyncText is the footer's "last sync" part.
func (m Model) lastSyncText() (string, tone) {
	switch {
	case m.lastSyncErr != nil:
		return "last sync unreadable", toneWarn
	case m.lastSync == nil:
		return "last sync never", toneDim
	}
	s := "last sync " + ago(m.now().Sub(m.lastSync.At))
	if m.lastSync.Failures > 0 {
		return fmt.Sprintf("%s, %d failed", s, m.lastSync.Failures), toneWarn
	}
	return s, toneDim
}

func ago(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	}
	return fmt.Sprintf("%dd ago", int(d.Hours()/24))
}

// counts returns how many items are ticked and how many CLIs show an update.
func (m Model) counts() (selected, updates int) {
	selected = len(m.draft.CLIs) + len(m.draft.Krew.Plugins) + len(m.draft.Helm.Repos) + len(m.draft.Helm.Plugins)
	if m.st == nil {
		return selected, 0
	}
	for name, pol := range m.draft.CLIs {
		cs := m.st.CLIs[name]
		if cs.Err != nil || cs.Active == nil {
			continue
		}
		if target, _, ok := pol.Resolve(cs.Available, cs.Active); ok && cs.Active.Less(target) {
			updates++
		}
	}
	return selected, updates
}

func (m Model) tabCount(tab int) int {
	switch tab {
	case tabCLIs:
		return len(m.draft.CLIs)
	case tabKrew:
		return len(m.draft.Krew.Plugins)
	case tabRepos:
		return len(m.draft.Helm.Repos)
	}
	return len(m.draft.Helm.Plugins)
}

// Fixed screen lines: title, tabs, rule above the body; rule, status and
// footer below it.
const chromeLines = 6

func (m Model) bannerLines() []string {
	if !m.d.FirstRun {
		return nil
	}
	n := len(m.d.Adopted)
	var text string
	if n == 0 {
		text = "First run: nothing found on this machine, so a starter set is ticked. Review and press s to apply."
	} else {
		noun := "tools"
		if n == 1 {
			noun = "tool"
		}
		text = fmt.Sprintf("First run: found %d %s already on this machine and ticked them. Review and press s to apply.", n, noun)
	}
	w := max(10, m.width-2)
	wrapped := lipgloss.Wrap(text, w, " ")
	var out []string
	for _, l := range strings.Split(wrapped, "\n") {
		out = append(out, " "+m.sty.banner.Render(strings.TrimRight(l, " ")))
	}
	return out
}

// bodyHeight is what is left for the tab's content.
func (m Model) bodyHeight() int {
	return max(1, m.height-chromeLines-len(m.bannerLines()))
}

// listHeight is the number of table rows that fit.
func (m Model) listHeight() int {
	rows := m.visibleRows()
	return max(1, m.bodyHeight()-len(m.notes(m.tab, rows))-1) // -1: column titles
}

// View renders the screen.
func (m Model) View() tea.View {
	w := m.width
	var lines []string
	lines = append(lines, m.titleLine(), m.tabsLine())
	lines = append(lines, m.tabRule())
	lines = append(lines, m.bannerLines()...)

	body := m.body()
	h := m.bodyHeight()
	if len(body) > h {
		body = body[:h]
	}
	for len(body) < h {
		body = append(body, "")
	}
	lines = append(lines, body...)
	lines = append(lines, m.bottomRule(), m.statusLine(), m.footer())

	fit := lipgloss.NewStyle().MaxWidth(w)
	for i, l := range lines {
		if lipgloss.Width(l) > w {
			lines[i] = fit.Render(l)
		}
	}
	if len(lines) > m.height {
		lines = lines[:m.height]
	}
	v := tea.NewView(strings.Join(lines, "\n"))
	v.AltScreen = true
	v.WindowTitle = "dittybag"
	return v
}

func (m Model) titleLine() string {
	s := m.sty
	left := " " + s.brand.Render("dittybag")
	hints := []string{"tab switch", "space toggle", "s apply", "? help"}
	for len(hints) > 0 {
		right := s.dim.Render(strings.Join(hints, " · ")) + " "
		if gap := m.width - lipgloss.Width(left) - lipgloss.Width(right); gap >= 2 {
			return left + strings.Repeat(" ", gap) + right
		}
		hints = hints[:len(hints)-1]
	}
	return left
}

// tabSpans returns each tab's label and its start column.
func (m Model) tabSpans() (labels []string, starts []int) {
	x := 1
	for i, name := range tabNames {
		label := fmt.Sprintf(" %s %d ", name, m.tabCount(i))
		labels = append(labels, label)
		starts = append(starts, x)
		x += lipgloss.Width(label) + 1
	}
	return labels, starts
}

func (m Model) tabsLine() string {
	s := m.sty
	var b strings.Builder
	b.WriteString(" ")
	for i := range tabNames {
		name, count := tabNames[i], fmt.Sprintf("%d", m.tabCount(i))
		if i == m.tab {
			b.WriteString(" " + s.tabActive.Render(name) + " " + s.accent.Render(count) + " ")
		} else {
			b.WriteString(" " + s.tabIdle.Render(name) + " " + s.faint.Render(count) + " ")
		}
		b.WriteString(" ")
	}
	return b.String()
}

func (m Model) tabRule() string {
	s := m.sty
	labels, starts := m.tabSpans()
	a, aw := starts[m.tab], lipgloss.Width(labels[m.tab])
	w := m.width
	if a >= w {
		return s.rule.Render(strings.Repeat("─", w))
	}
	aw = min(aw, w-a)
	return s.rule.Render(strings.Repeat("─", a)) + s.ruleActive.Render(strings.Repeat("━", aw)) +
		s.rule.Render(strings.Repeat("─", max(0, w-a-aw)))
}

func (m Model) bottomRule() string {
	s := m.sty
	n := len(m.visibleRows())
	h := m.listHeight()
	var info string
	if q := m.filter[m.tab]; q != "" {
		info = fmt.Sprintf("filter %q: %d", q, n)
	}
	if n > h && m.mode != modeHelp && m.mode != modeAdd {
		off := m.offset[m.tab]
		pos := fmt.Sprintf("%d-%d of %d", off+1, min(n, off+h), n)
		if info != "" {
			info += " · " + pos
		} else {
			info = pos
		}
	}
	if info == "" || lipgloss.Width(info)+6 > m.width {
		return s.rule.Render(strings.Repeat("─", m.width))
	}
	left := m.width - lipgloss.Width(info) - 4
	return s.rule.Render(strings.Repeat("─", left)) + " " + s.dim.Render(info) + " " + s.rule.Render("──")
}

func (m Model) statusLine() string {
	s := m.sty
	switch {
	case m.mode == modeQuit:
		return " " + s.warn.Bold(true).Render("Discard changes? [y/N]")
	case m.mode == modeFilter:
		return " " + m.input.View()
	case m.status != "":
		return " " + s.tone(m.tone).Render(truncate(m.status, m.width-2))
	case m.loading:
		return " " + m.spin.View() + " " + s.dim.Render("checking versions...")
	}
	if r, ok := m.currentRow(); ok && r.desc != "" && m.mode == modeBrowse {
		text := r.desc
		if r.key.kind == kindCLI && r.ticked {
			text += " · p cycles pin, minor, latest"
		}
		return " " + s.dim.Render(truncate(text, m.width-2))
	}
	return ""
}

func (m Model) footer() string {
	s := m.sty
	sel, upd := m.counts()
	noun := "updates"
	if upd == 1 {
		noun = "update"
	}
	sep := s.faint.Render(" · ")
	apply := s.key.Render("s") + s.dim.Render(" apply")
	if m.dirty() {
		apply = s.accentBold.Render("s apply")
	}
	last, lt := m.lastSyncText()
	return " " + s.text.Render(fmt.Sprintf("%d selected", sel)) + sep +
		s.tone(map[bool]tone{true: toneAccent, false: toneDim}[upd > 0]).Render(fmt.Sprintf("%d %s", upd, noun)) + sep +
		apply + sep + s.tone(lt).Render(last)
}

// body is the tab content, help or the add dialog.
func (m Model) body() []string {
	switch m.mode {
	case modeHelp:
		return m.helpLines()
	case modeAdd:
		return m.addLines()
	}
	rows := m.visibleRows()
	out := m.notes(m.tab, rows)
	if len(rows) == 0 {
		if q := m.filter[m.tab]; q != "" {
			out = append(out, m.sty.dim.Render(fmt.Sprintf("  nothing matches %q; esc clears the filter", q)))
		}
		return out
	}
	nameW, widths := layout(m.tab, rows, m.width)
	out = append(out, m.renderHeader(m.tab, nameW, widths))
	h := m.listHeight()
	off := max(0, min(m.offset[m.tab], len(rows)-h))
	for i := off; i < len(rows) && i < off+h; i++ {
		out = append(out, m.renderRow(rows[i], i == m.cursor[m.tab], nameW, widths))
	}
	return out
}

func (m Model) helpLines() []string {
	s := m.sty
	keys := [][2]string{
		{"tab / shift+tab", "switch tabs (or 1-4)"},
		{"j k / arrows", "move"},
		{"space", "tick or untick"},
		{"p", "cycle the CLI's policy: pin, minor, latest"},
		{"a", "add a helm repo or plugin"},
		{"/", "filter this tab; esc clears"},
		{"r", "check versions again"},
		{"s", "review and apply the changes"},
		{"q", "quit"},
	}
	out := []string{"", "  " + s.bold.Render("Keys"), ""}
	for _, k := range keys {
		out = append(out, "  "+s.key.Render(pad(k[0], 18))+s.dim.Render(k[1]))
	}
	out = append(out, "", "  "+s.dim.Render("Nothing changes until you press s and confirm. Unticking something"),
		"  "+s.dim.Render("installed removes it on apply."), "", "  "+s.faint.Render("press any key to close"))
	return out
}
