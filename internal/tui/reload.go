package tui

import (
	tea "charm.land/bubbletea/v2"

	"github.com/Andr0id88/dittybag/internal/config"
)

// diskMsg is the config on disk as r found it.
type diskMsg struct {
	cfg     *config.Config // nil: there is none
	changed bool           // it is not the one this session loaded or saved
	err     error
}

// recheck is r: it first looks whether the config on disk changed outside
// this session (another dittybag, a hand edit) and offers to reload it,
// then checks versions and health again (recheckNow).
func (m Model) recheck() (tea.Model, tea.Cmd) {
	load := m.d.LoadConfig
	if load == nil {
		return m.recheckNow()
	}
	return m, func() tea.Msg {
		cfg, changed, err := load()
		return diskMsg{cfg: cfg, changed: changed, err: err}
	}
}

// gotDisk reloads a changed config: at once when the session has nothing
// unsaved, after asking when it does.
func (m Model) gotDisk(msg diskMsg) (tea.Model, tea.Cmd) {
	if m.mode != modeBrowse {
		return m, nil // another screen opened meanwhile; r again reloads
	}
	switch {
	case msg.err != nil:
		m.setStatus("the config on disk could not be read, not reloaded: "+oneLine(msg.err.Error()), toneErr)
		return m.recheckNow()
	case !msg.changed:
		return m.recheckNow()
	case m.dirty() || m.pendingCount() > 0:
		cfg := msg.cfg
		m.askYN("Config changed on disk. Reload and discard your changes? [y/N]", "reload",
			func(m Model) (tea.Model, tea.Cmd) { return m.reload(cfg) })
		return m, nil
	}
	return m.reload(msg.cfg)
}

// pendingCount is the number of removals waiting for s.
func (m Model) pendingCount() int {
	r := m.Removals()
	return len(r.CLIs) + len(r.KrewPlugins) + len(r.HelmRepos) + len(r.HelmPlugins)
}

// reload makes the config on disk the session's saved selection, draft and
// starting point, drops the session's edits and undo steps, and checks
// again. A config that is gone leaves the draft as it is, unsaved.
func (m Model) reload(cfg *config.Config) (tea.Model, tea.Cmd) {
	if m.d.AdoptConfig != nil {
		m.d.AdoptConfig(cfg)
	}
	restore := m.holdCursor()
	if cfg == nil {
		m.saved = &config.Config{Version: 1, BinDir: m.saved.BinDir}
		m.setStatus("the config file is gone; w or s writes your selection again", toneWarn)
	} else {
		m.saved, m.draft, m.initial = cloneConfig(cfg), cloneConfig(cfg), cloneConfig(cfg)
		m.unticked = map[itemKey]bool{}
		m.d.FirstRun = false
		m.setStatus("reloaded the config from disk", toneOK)
	}
	m.undo, m.redo = nil, nil // the steps were relative to the old selection
	m.invalidate()
	restore()
	m.scroll()
	return m.recheckNow()
}
