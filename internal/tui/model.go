// Package tui is kgear's interactive screen: tabs of tools to tick, with
// every decision about what changes left to the planner.
package tui

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"reflect"
	"slices"
	"strings"
	"time"

	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"github.com/Andr0id88/kgear/internal/apply"
	"github.com/Andr0id88/kgear/internal/catalog"
	"github.com/Andr0id88/kgear/internal/config"
	"github.com/Andr0id88/kgear/internal/doctor"
	"github.com/Andr0id88/kgear/internal/krew"
	"github.com/Andr0id88/kgear/internal/plan"
	"github.com/Andr0id88/kgear/internal/takeover"
	"github.com/Andr0id88/kgear/internal/version"
)

// Deps is what the TUI needs from the outside world.
type Deps struct {
	Config   *config.Config // as loaded, or as adopted on first run
	FirstRun bool
	// WelcomeSeen skips the first-run welcome: it was dismissed on an
	// earlier start that saved nothing.
	WelcomeSeen bool
	// SaveWelcomeSeen records that the welcome was dismissed (in ui.yaml);
	// it runs off the UI loop, and a failure is only a note. nil records
	// nothing.
	SaveWelcomeSeen func() error
	Adopted         []string // "cli:kubectl", "krew:neat", "helm-repo:x", "helm-plugin:y"
	Observe         func(ctx context.Context, cfg *config.Config) plan.State
	KrewIndex       func(ctx context.Context) ([]krew.IndexEntry, error)
	Catalog         *catalog.Catalog
	// BinDir is where kgear installs CLIs, as shown to the user (~ for $HOME).
	BinDir string
	// BinDirAbs is the same directory as an absolute path, for copying a
	// tool's path; "" falls back to BinDir.
	BinDirAbs string
	// Apply runs a plan under the sync lock. The error is apply.ErrLocked or
	// a setup failure; per-action failures are in the Result. Call it only
	// after SaveConfig: it resolves helm and krew from the last saved config.
	// on receives Apply's events, one at a time.
	Apply func(ctx context.Context, p plan.Plan, on func(apply.Event)) (apply.Result, error)
	// SaveConfig writes the selection. It refuses with ErrConfigChanged
	// when the config on disk is no longer the one this session loaded or
	// last saved, and with apply.ErrLocked while a sync runs; nothing is
	// written then.
	SaveConfig func(*config.Config) error
	// LoadConfig reads the config on disk now (nil when there is none) and
	// reports whether it differs from the one this session loaded or last
	// saved. nil leaves r without a reload.
	LoadConfig func() (cfg *config.Config, changed bool, err error)
	// AdoptConfig makes cfg, as LoadConfig returned it, the session's
	// baseline: what the next SaveConfig expects on disk.
	AdoptConfig func(cfg *config.Config)
	LastSync    func() (*apply.Summary, error)
	// Versions fetches a tool's releases for the version picker when
	// Observe did not (pinned or unticked tools).
	Versions func(ctx context.Context, tool string) ([]version.V, error)
	// Released returns the release dates Versions last learned for a
	// tool, from disk only; nil, or a nil map, shows no ages.
	Released func(tool string) map[version.V]time.Time
	// Takeover counts, after an apply, the old copies that still shadow
	// managed tools and whether PATH would still miss the bin dir; nil
	// skips the hint.
	Takeover func(ctx context.Context) (copies int, path bool)
	// Context bounds the async loads (the command's signal context); nil
	// means context.Background().
	Context context.Context
	// Version is kgear's own version for the header; "" leaves it out.
	Version string
	// CronStatus returns kgear's crontab lines; none means cron is off.
	// An error wrapping exec.ErrNotFound (no crontab command) leaves cron
	// out of the header; nil does too.
	CronStatus func(ctx context.Context) (lines []string, err error)
	// CronBinary is the resolved path of the running binary, which the cron
	// line runs. An error (a temporary go build) is shown instead of the
	// confirm screen.
	CronBinary func() (string, error)
	// CronInstall and CronRemove edit only kgear's crontab line; every
	// other byte of the crontab stays. CronInstall refuses a temporary
	// binary as the CLI does.
	CronInstall func(ctx context.Context, bin string) error
	CronRemove  func(ctx context.Context) error
	// Doctor runs the health checks of `kgear doctor` in scope
	// (doctor.Local or doctor.Cluster; read-only, the cluster checks keep
	// their own timeouts). An error is shown on the Health tab; nil leaves
	// the tab without checks.
	Doctor func(ctx context.Context, scope doctor.Scope) ([]doctor.Check, error)
	// TakeoverPlan renders `kgear takeover`'s block, probing who owns
	// each old copy. The TUI only shows and copies it.
	TakeoverPlan func(ctx context.Context) (takeover.Block, error)
	// Open opens a URL in the browser through the guarded runner; an error
	// (no opener, no display) makes the TUI show and copy the URL instead.
	// nil always falls back.
	Open func(ctx context.Context, url string) error
	// Mouse turns on mouse reporting (clicks and the wheel). The command
	// sets it unless --no-mouse or KGEAR_NO_MOUSE is given.
	Mouse bool
	// Theme is the theme to start with (see ResolveTheme); "" is kgear.
	Theme string
	// NoColor is set when NO_COLOR is: the theme stays mono and T says so.
	NoColor bool
	// SaveTheme stores the theme T switched to as the user's preference;
	// it runs off the UI loop. nil keeps the choice for this session only.
	SaveTheme func(name string) error
	// Notice is a one-line message for the status line at start, such as
	// an unreadable ui.yaml.
	Notice string
}

// ErrConfigChanged is SaveConfig's refusal to overwrite a config another
// writer changed; r reloads it.
var ErrConfigChanged = errors.New("config changed outside kgear; press r to reload")

// question is a yes/no prompt in the message line; anything but y is no.
type question struct {
	prompt   string
	yesLabel string
	yes      func(Model) (tea.Model, tea.Cmd)
}

// mode is the screen the model is on.
type mode int

const (
	modeBrowse mode = iota
	modeFilter
	modeAdd
	modeAsk // a yes/no question in the message line (m.ask)
	modeHelp
	modePicker
	modeConfirm
	modeApplying
	modeResult
	modeDetails  // the details overlay on narrow screens
	modeCron     // install or remove the cron line
	modeTakeover // the takeover commands
	modeWelcome  // the first-run welcome card
)

// cronState is what the header says about cron.
type cronState int

const (
	cronLoading cronState = iota
	cronOn
	cronOff
	cronUnknown // the read failed
	cronAbsent  // no crontab command, or no way to ask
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
	cronMsg struct {
		lines []string
		err   error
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

	unticked map[itemKey]bool // unticked this session; removed on apply if installed
	// justTicked lists CLIs ticked by the current key, to look up releases.
	justTicked []string
	stash      stash

	st      *plan.State // nil until the first Observe returns
	loading bool
	// stale lists the items the last apply changed while st still predates
	// it; their rows say checking... until the observe in flight returns.
	stale       map[itemKey]bool
	obsSeq      int
	krewIdx     []krew.IndexEntry
	krewIdxErr  error
	krewIdxDone bool
	lastSync    *apply.Summary
	lastSyncErr error
	cron        cronState
	cronEntries []string // kgear's crontab lines when cron is on
	cronBusy    bool     // a crontab change is running
	cronAsk     cronAsk
	health      health
	startDoctor tea.Cmd // the first local doctor run, for Init
	tk          takeoverView
	// tkHint is what Takeover last said about old copies (at start and
	// after an apply); tkHintKnown is false until it answered.
	tkHint      hint
	tkHintKnown bool
	tkHintSeq   int // the hint request whose answer counts; newer sources bump it
	homeCursor  int // the selected next step on Home
	// homeArmed is set when a click selected the step under homeCursor,
	// of kind homeArmedKind; a second click on that same step acts.
	homeArmed     bool
	homeArmedKind stepKind
	// stepsBuf caches Home's next steps for one update and its render,
	// like rowsBuf; stepsOK is false whenever they may have changed.
	stepsBuf []homeStep
	stepsOK  bool
	versions map[string][]version.V             // releases fetched for the picker
	released map[string]map[version.V]time.Time // and their dates

	// rowsBuf caches the current tab's visible rows for one update and its
	// render; rowsOK is false whenever something they depend on changed.
	rowsBuf []row
	rowsTab int
	rowsOK  bool
	// counts caches applyCounts (a plan.Build) between changes to the
	// draft, the removals or the state; countsOK is false after any.
	counts   applyCount
	countsOK bool
	helpOff  int // help scroll

	undo, redo []snapshot // selection changes of this session, newest last
	undoSeq    int        // the last step's seq
	saving     bool       // w is writing the config
	savingSeq  int        // undoSeq when w was pressed

	tab    int
	cursor [numTabs]int
	offset [numTabs]int
	filter [numTabs]string

	mode   mode
	ask    question        // the question of modeAsk
	input  textinput.Model // filter
	add    addForm
	pick   picker
	run    run
	status string
	tone   tone

	runSeq int // the last run's id
	// healthDelay is how long the Health tab must stay open before its
	// first cluster run starts; healthWait is the pending timer's seq, 0
	// when none waits.
	healthDelay time.Duration
	healthWait  int
	healthSeq   int
	frameEvery  time.Duration // how often the applying screen takes in progress

	// width is the frame's width: the terminal's, capped at
	// maxFrameWidth. termWidth is the terminal's.
	width, height int
	termWidth     int
	spin          spinner.Model
	sty           styles
	theme         string // the theme's name
	dark          bool   // the terminal's background is dark
	// welcomeShown is set when this session opened on the welcome card.
	welcomeShown bool
	// themeSaving is set while a theme save runs; T meanwhile only switches
	// and the save that ends starts one more for the theme then current,
	// so saves never overlap and the file ends on the last choice.
	themeSaving bool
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
		unticked: map[itemKey]bool{},
		versions: map[string][]version.V{},
		released: map[string]map[version.V]time.Time{},
		stash:    stash{clis: map[string]config.Policy{}, repos: map[string]string{}, plugins: map[string]string{}},
		loading:  true,
		width:    80, height: 24, termWidth: 80,
		frameEvery:  frameEvery,
		healthDelay: healthDelay,
		theme:       ThemeKgear,
		dark:        true,
		spin:        spinner.New(spinner.WithSpinner(spinner.MiniDot)),
	}
	if ValidTheme(d.Theme) {
		m.theme = d.Theme
	}
	if d.NoColor {
		m.theme = ThemeMono
	}
	m.sty = newStyles(newTheme(m.theme, m.dark), m.dark)
	if d.Notice != "" {
		m.setStatus(d.Notice, toneWarn)
	}
	if d.Context != nil {
		m.ctx = d.Context
	}
	if d.FirstRun {
		m.saved = cloneConfig(&config.Config{Version: 1, BinDir: cfg.BinDir})
		// The welcome first (once), then the CLIs tab to review what is ticked.
		m.tab = tabCLIs
		if !d.WelcomeSeen {
			m.mode, m.welcomeShown = modeWelcome, true
		}
	}
	if d.Takeover == nil {
		m.tkHintKnown = true // nothing will tell; there is nothing to wait for
	}
	m.input = textinput.New()
	m.input.Prompt = "/ "
	m.input.Placeholder = "filter"
	m.applyStyles()
	if d.KrewIndex == nil {
		m.krewIdxDone = true
	}
	if d.CronStatus == nil {
		m.cron = cronAbsent
	}
	// The local checks start with the program; Init sends the command.
	m, m.startDoctor = m.runDoctor(false)
	return m
}

// WelcomeShown reports whether the session opened on the welcome card,
// however it was left (a key, q or ctrl+c): it is not shown again.
func (m Model) WelcomeShown() bool { return m.welcomeShown }

// Saved is the selection on disk as the session ends: what exit messages
// should judge.
func (m Model) Saved() *config.Config { return cloneConfig(m.saved) }

// cloneConfig deep-copies c with non-nil maps.
func cloneConfig(c *config.Config) *config.Config {
	out := &config.Config{Version: c.Version, BinDir: c.BinDir, MinAge: c.MinAge,
		CLIs: map[string]config.Policy{},
		Krew: config.KrewConfig{Enabled: c.Krew.Enabled, Plugins: slices.Clone(c.Krew.Plugins)},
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

// edited reports whether the user changed the selection during this
// session. On a first run the detected selection is unsaved (dirty) without
// the user having touched anything, so quitting only asks when both hold.
func (m Model) edited() bool {
	return !reflect.DeepEqual(cloneConfig(m.initial), cloneConfig(m.draft))
}

// Init starts the async loads.
func (m Model) Init() tea.Cmd {
	return tea.Batch(tea.RequestBackgroundColor, m.spin.Tick, m.observe(), m.loadKrewIndex(), m.loadLastSync(), m.loadCron(), m.startDoctor, m.loadTakeoverHint())
}

// takeoverHintMsg is Takeover's word on old copies, for request seq.
type takeoverHintMsg struct {
	seq int
	h   hint
}

// loadTakeoverHint asks Takeover, which only lists directories (no owner
// is probed), whether old copies shadow managed tools, for Home. The answer
// counts only while tkHintSeq is unchanged: bump it first to supersede an
// older request.
func (m Model) loadTakeoverHint() tea.Cmd {
	tk, ctx, seq := m.d.Takeover, m.ctx, m.tkHintSeq
	if tk == nil {
		return nil
	}
	return func() tea.Msg {
		var h hint
		h.copies, h.path = tk(ctx)
		return takeoverHintMsg{seq: seq, h: h}
	}
}

func (m Model) loadCron() tea.Cmd {
	cs, ctx := m.d.CronStatus, m.ctx
	if cs == nil {
		return nil
	}
	return func() tea.Msg {
		lines, err := cs(ctx)
		return cronMsg{lines: lines, err: err}
	}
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
	m.invalidate() // rows and counts depend on loading
	m.obsSeq++
	m.loading = true
	m.versions = map[string][]version.V{} // the picker fetches releases again
	m.released = map[string]map[version.V]time.Time{}
	return m, tea.Batch(m.spin.Tick, m.observe())
}

// restyle rebuilds the styles for the theme and background.
func (m *Model) restyle() {
	m.sty = newStyles(newTheme(m.theme, m.dark), m.dark)
	m.applyStyles()
}

// themeSavedMsg is the outcome of saving the theme preference.
type themeSavedMsg struct {
	name string
	err  error
}

// cycleTheme is T: the next theme, at once; the preference is saved in
// the background.
func (m Model) cycleTheme() (tea.Model, tea.Cmd) {
	if m.d.NoColor {
		m.setStatus("NO_COLOR is set; themes are off", toneDim)
		return m, nil
	}
	m.theme = nextTheme(m.theme)
	m.restyle()
	m.setStatus("theme: "+m.theme, toneAccent)
	if m.themeSaving {
		return m, nil // saved when the running save ends
	}
	return m.saveTheme()
}

// saveTheme saves the current theme off the UI loop.
func (m Model) saveTheme() (Model, tea.Cmd) {
	save, name := m.d.SaveTheme, m.theme
	if save == nil {
		return m, nil
	}
	m.themeSaving = true
	return m, func() tea.Msg { return themeSavedMsg{name: name, err: save(name)} }
}

// gotThemeSaved ends a theme save: a failure is reported (the theme stays
// switched), and a theme chosen meanwhile is saved next.
func (m Model) gotThemeSaved(msg themeSavedMsg) (tea.Model, tea.Cmd) {
	m.themeSaving = false
	if msg.name != m.theme {
		return m.saveTheme() // the last choice is what counts
	}
	if msg.err != nil {
		m.setStatus("theme: "+msg.name+" (not saved: "+oneLine(msg.err.Error())+")", toneWarn)
	}
	return m, nil
}

func (m *Model) applyStyles() {
	m.input.SetStyles(m.sty.inputStyles())
	m.spin.Style = m.sty.accent
	m.add.setStyles(m.sty)
}

// Update handles a message. The visible rows are rebuilt once at the end
// and reused by the view; within the update they are built fresh.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	prev := m.stepsBuf
	m.rowsOK, m.stepsOK = false, false
	nm, cmd := m.update(msg)
	out := nm.(Model)
	if c := out.awaitHealth(); c != nil {
		cmd = tea.Batch(cmd, c)
	}
	out.cacheRows()
	if !out.countsOK {
		out.counts, out.countsOK = out.computeCounts(), true
	}
	out.cacheSteps(prev)
	return out, cmd
}

// invalidate marks everything derived from the draft, the removals and the
// state as stale: the rows and the apply counts. Every change to those calls
// it; a stale row would make a key act on the wrong item.
func (m *Model) invalidate() {
	m.rowsOK = false
	m.countsOK = false
	m.stepsOK = false
}

// cacheRows stores the current tab's visible rows for the render.
func (m *Model) cacheRows() {
	m.rowsOK = false
	m.rowsBuf, m.rowsTab, m.rowsOK = m.filtered(m.tab), m.tab, true
}

// holdCursor remembers the row under each tab's cursor; the returned
// function puts the cursors back on those rows after the rows regrouped
// (a refresh can move a tool to another section). A row that is gone
// keeps its index.
func (m *Model) holdCursor() func() {
	var keys [numTabs]*itemKey
	for t := range numTabs {
		rows := m.filtered(t)
		if c := m.cursor[t]; c >= 0 && c < len(rows) {
			k := rows[c].key
			keys[t] = &k
		}
	}
	return func() {
		m.rowsOK = false
		for t := range numTabs {
			if keys[t] == nil {
				continue
			}
			for i, r := range m.filtered(t) {
				if r.key == *keys[t] {
					m.cursor[t] = i
					break
				}
			}
		}
	}
}

func (m Model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.termWidth, m.height = msg.Width, msg.Height
		m.width = min(msg.Width, maxFrameWidth)
		m.input.SetWidth(max(10, m.width-4))
		m.add.setWidth(m.dialogWidth())
		if m.mode == modeDetails && m.wide() {
			m.mode = modeBrowse // the pane shows it now
		}
		m.scroll()
		if m.mode == modePicker {
			m.pickScroll()
		}
		return m, nil
	case tea.BackgroundColorMsg:
		m.dark = msg.IsDark()
		m.restyle()
		return m, nil
	case themeSavedMsg:
		return m.gotThemeSaved(msg)
	case welcomeSavedMsg:
		return m.gotWelcomeSaved(msg)
	case stateMsg:
		if msg.seq != m.obsSeq {
			return m, nil // a newer observe is on its way
		}
		st := msg.st
		restore := m.holdCursor()
		m.st, m.loading, m.stale = &st, false, nil
		m.invalidate()
		restore()
		m.scroll()
		return m.checkTicked() // CLIs ticked while this observe ran
	case versionsMsg:
		return m.gotVersions(msg)
	case savedMsg:
		return m.gotSaved(msg)
	case runEventMsg:
		return m.gotEvent(msg)
	case applyFrameMsg:
		return m.gotFrame(msg)
	case applyDoneMsg:
		return m.applyDone(msg)
	case writtenMsg:
		return m.gotWritten(msg)
	case diskMsg:
		return m.gotDisk(msg)
	case openedMsg:
		return m.gotOpened(msg)
	case tea.MouseWheelMsg:
		return m.wheel(msg)
	case tea.MouseClickMsg:
		switch m.mode {
		case modeBrowse:
			return m.click(msg)
		case modeWelcome:
			return m.leaveWelcome()
		}
		return m, nil
	case takeoverHintMsg:
		if msg.seq == m.tkHintSeq {
			m.tkHint, m.tkHintKnown = msg.h, true
		}
		return m, nil
	case krewIndexMsg:
		restore := m.holdCursor()
		m.krewIdx, m.krewIdxErr, m.krewIdxDone = msg.entries, msg.err, true
		restore()
		m.scroll()
		return m, nil
	case lastSyncMsg:
		m.lastSync, m.lastSyncErr = msg.sum, msg.err
		return m, nil
	case doctorMsg:
		return m.gotDoctor(msg)
	case healthDwellMsg:
		return m.gotDwell(msg)
	case cronDoneMsg:
		return m.gotCronDone(msg)
	case takeoverMsg:
		return m.gotTakeover(msg)
	case cronMsg:
		m.cronEntries = nil // the cron row stays first: no cursor to hold
		switch {
		case errors.Is(msg.err, exec.ErrNotFound):
			m.cron = cronAbsent
		case msg.err != nil:
			m.cron = cronUnknown
		case len(msg.lines) > 0:
			m.cron = cronOn
			m.cronEntries = msg.lines
		default:
			m.cron = cronOff
		}
		return m, nil
	case spinner.TickMsg:
		if !m.loading && m.krewIdxDone && !m.pick.loading && !m.health.loading() && !m.tk.loading && m.mode != modeApplying {
			return m, nil
		}
		var cmd tea.Cmd
		m.spin, cmd = m.spin.Update(msg)
		return m, cmd
	case tea.KeyPressMsg:
		m.homeArmed = false
		if msg.String() == "ctrl+c" {
			if m.mode == modeApplying {
				return m.cancelRun()
			}
			return m, tea.Quit
		}
		switch m.mode {
		case modeWelcome:
			if msg.String() == "q" {
				return m, tea.Quit
			}
			return m.leaveWelcome()
		case modeApplying:
			return m.updateApplying(msg)
		case modePicker:
			return m.updatePicker(msg)
		case modeConfirm:
			return m.updateConfirm(msg)
		case modeResult:
			return m.updateResult(msg)
		case modeAsk:
			q := m.ask
			m.mode, m.ask = modeBrowse, question{}
			if (msg.String() == "y" || msg.String() == "Y") && q.yes != nil {
				return q.yes(m)
			}
			return m, nil
		case modeHelp:
			return m.updateHelp(msg)
		case modeDetails:
			return m.updateDetails(msg)
		case modeCron:
			return m.updateCron(msg)
		case modeTakeover:
			return m.updateTakeover(msg)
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
	if t, ok := tabKey(msg.String()); ok {
		m.tab = t
		m.scroll()
		return m, nil
	}
	if m.tab == tabHome {
		if nm, cmd, ok := m.homeKey(msg); ok {
			return nm, cmd
		}
	}
	switch msg.String() {
	case "q":
		quit := func(m Model) (tea.Model, tea.Cmd) { return m, tea.Quit }
		switch n := m.pendingCount(); {
		case m.dirty() && m.edited():
			m.askYN("Discard changes? [y/N]", "discard and quit", quit)
			return m, nil
		case n > 0:
			// Saved with w, but unticked items are still installed.
			what := "1 removal has"
			if n > 1 {
				what = fmt.Sprintf("%d removals have", n)
			}
			m.askYN(what+" not been applied. Quit anyway? [y/N]", "quit", quit)
			return m, nil
		}
		return m, tea.Quit
	case "tab", "right", "l":
		m.tab = (m.tab + 1) % numTabs
	case "shift+tab", "left", "h":
		m.tab = (m.tab + numTabs - 1) % numTabs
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
		if m.tab == tabHealth {
			break // checks are not ticked
		}
		before := m.snap()
		label := m.toggle()
		m.record(before, label)
		m.scroll()
		return m.checkTicked()
	case "p":
		return m.cyclePolicy()
	case "u":
		return m.bumpOne()
	case "U":
		return m.bumpAll()
	case "A":
		return m.tickAll()
	case "N":
		return m.selectAll(false)
	case "ctrl+z":
		return m.undoStep()
	case "ctrl+y":
		return m.redoStep()
	case "c":
		return m.copySelected()
	case "o":
		return m.openSelected()
	case "w":
		return m.write()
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
		restore := m.holdCursor()
		m.filter[m.tab] = ""
		restore()
	case "?":
		m.mode = modeHelp
		m.helpOff = 0
	case "T":
		return m.cycleTheme()
	case "i":
		if !m.wide() {
			m.mode = modeDetails
		}
	case "r":
		return m.recheck()
	case "s":
		return m.startApply()
	case "enter", "v":
		switch m.tab {
		case tabKrew:
			if msg.String() == "enter" {
				return m.setupKrew()
			}
		case tabCLIs:
			return m.openPicker()
		case tabHealth:
			if msg.String() == "enter" {
				return m.healthEnter()
			}
		}
	}
	m.scroll()
	return m, nil
}

// tabKey maps the number keys 1 to numTabs to a tab.
func tabKey(k string) (int, bool) {
	if len(k) != 1 || k[0] < '1' || k[0] > '9' {
		return 0, false
	}
	t := int(k[0] - '1')
	return t, t < numTabs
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
		restore := m.holdCursor()
		m.filter[m.tab] = ""
		restore()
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

// askYN puts a yes/no question in the message line; y runs yes.
func (m *Model) askYN(prompt, yesLabel string, yes func(Model) (tea.Model, tea.Cmd)) {
	m.mode = modeAsk
	m.ask = question{prompt: prompt, yesLabel: yesLabel, yes: yes}
}

// visibleRows are the current tab's rows after its filter, from the cache
// when it is current.
func (m Model) visibleRows() []row {
	if m.rowsOK && m.rowsTab == m.tab {
		return m.rowsBuf
	}
	return m.filtered(m.tab)
}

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

// move moves the cursor over the selectable rows; section headers are
// not rows.
func (m *Model) move(n int) {
	rows := len(m.visibleRows())
	m.cursor[m.tab] = max(0, min(rows-1, m.cursor[m.tab]+n))
}

// scroll clamps the cursor and keeps it inside the visible window, with
// the header of its section when the cursor is the section's first row.
// The offset counts table lines, headers included. It caches the rows: it
// runs after whatever changed them.
func (m *Model) scroll() {
	m.cacheRows()
	rows := m.visibleRows()
	c := max(0, min(len(rows)-1, m.cursor[m.tab]))
	m.cursor[m.tab] = c
	ents := m.entries(rows)
	ci := entryIndex(ents, c)
	top := ci
	if ci > 0 && ents[ci-1].row < 0 {
		top = ci - 1
	}
	h := max(1, m.listHeight())
	off := m.offset[m.tab]
	if top < off {
		off = top
	}
	if ci >= off+h {
		off = ci - h + 1
	}
	m.offset[m.tab] = max(0, min(off, len(ents)-h))
}

// toggle ticks or unticks the row under the cursor and names what it did
// for undo. Health rows are not ticked.
func (m *Model) toggle() string {
	r, ok := m.currentRow()
	if !ok || r.key.kind == kindCheck || r.key.kind == kindCron {
		return ""
	}
	if r.ticked {
		m.untick(r.key)
		return "untick " + r.name
	}
	m.tick(r.key)
	return "tick " + r.name
}

func (m *Model) untick(k itemKey) {
	m.invalidate()
	d := m.draft
	switch k.kind {
	case kindCLI:
		m.stash.clis[k.name] = d.CLIs[k.name]
		delete(d.CLIs, k.name)
		if k.name == "helm" && len(d.Helm.Repos)+len(d.Helm.Plugins) > 0 {
			m.setStatus("helm repos and plugins need helm; they will fail on apply without it", toneWarn)
		}
		if k.name == "kubectl" && (d.Krew.Enabled || len(d.Krew.Plugins) > 0) {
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
	m.invalidate()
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
		m.justTicked = append(m.justTicked, k.name)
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

// checking reports whether k's status waits for the observe in flight: a
// CLI ticked whose releases were never fetched (plan.Build would call it
// unresolvable), or an item the last apply changed. Such an item is neither
// counted nor an error until the state arrives.
func (m Model) checking(k itemKey) bool {
	if !m.loading || m.st == nil {
		return false
	}
	if m.stale[k] {
		return true
	}
	if k.kind != kindCLI {
		return false
	}
	pol, ticked := m.draft.CLIs[k.name]
	cs := m.st.CLIs[k.name]
	return ticked && pol.Kind != config.Pin && cs.Err == nil && len(cs.Available) == 0
}

// checkTicked re-observes when a CLI ticked by this key tracks releases
// that were never fetched (Observe fetches only for configured CLIs).
func (m Model) checkTicked() (Model, tea.Cmd) {
	names := m.justTicked
	if m.st == nil {
		return m, nil // the first Observe is still running; checked when it returns
	}
	m.justTicked = nil
	for _, n := range names {
		cs := m.st.CLIs[n]
		if m.draft.CLIs[n].Kind != config.Pin && cs.Err == nil && len(cs.Available) == 0 {
			return m.refresh()
		}
	}
	return m, nil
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
	before := m.snap()
	m.draft.CLIs[r.name] = next
	m.invalidate()
	m.record(before, "policy of "+r.name)
	// A pinned tool's releases were never fetched; look them up now.
	if next.Kind != config.Pin && len(cs.Available) == 0 && m.st != nil && cs.Err == nil {
		return m.refresh()
	}
	return m, nil
}
