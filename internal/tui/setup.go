package tui

import tea "charm.land/bubbletea/v2"

// canSetupKrew offers setup only after an observation confirmed that the
// manager is absent. Merely visiting the tab never installs anything.
func (m Model) canSetupKrew() bool {
	return m.st != nil && !m.loading && m.st.KrewErr == nil && !m.st.KrewPresent && !m.draft.Krew.Enabled && len(m.draft.Krew.Plugins) == 0 && len(m.stale) == 0
}

func (m Model) setupKrew() (tea.Model, tea.Cmd) {
	if !m.canSetupKrew() {
		return m, nil
	}
	before := m.snap()
	m.draft.Krew.Enabled = true
	m.need("kubectl", "krew")
	m.invalidate()
	m.record(before, "set up krew")
	m.setStatus("krew setup selected; press s to review and install", toneAccent)
	return m.checkTicked()
}
