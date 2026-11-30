package tui

import (
	"maps"
	"reflect"
	"slices"

	tea "charm.land/bubbletea/v2"

	"github.com/Andr0id88/dittybag/internal/config"
)

// maxUndo caps the undo stack.
const maxUndo = 50

// snapshot is the selection as it was before one user action: everything
// a selection key changes (the draft, what was unticked and the stashed
// entries that re-ticking restores). label names the action; key is the
// row it acted on, where undo puts the cursor back.
type snapshot struct {
	draft    *config.Config
	unticked map[itemKey]bool
	stash    stash
	label    string
	key      itemKey
	hasKey   bool
	seq      int // when it was recorded; w drops the steps up to its press
}

func cloneStash(s stash) stash {
	return stash{clis: maps.Clone(s.clis), repos: maps.Clone(s.repos), plugins: maps.Clone(s.plugins)}
}

// snap copies the current selection, remembering the row under the cursor.
func (m Model) snap() snapshot {
	s := snapshot{draft: cloneConfig(m.draft), unticked: maps.Clone(m.unticked), stash: cloneStash(m.stash)}
	if r, ok := m.currentRow(); ok {
		s.key, s.hasKey = r.key, true
	}
	return s
}

// same reports whether the selection is still what s holds.
func (s snapshot) same(m Model) bool {
	return reflect.DeepEqual(s.draft, cloneConfig(m.draft)) &&
		reflect.DeepEqual(s.unticked, m.unticked) &&
		reflect.DeepEqual(s.stash, m.stash)
}

// record pushes before onto the undo stack when the action changed the
// selection; a new change drops what could be redone.
func (m *Model) record(before snapshot, label string) {
	if before.same(*m) {
		return
	}
	before.label = label
	m.undoSeq++
	before.seq = m.undoSeq
	m.undo = append(m.undo, before)
	if len(m.undo) > maxUndo {
		m.undo = m.undo[len(m.undo)-maxUndo:]
	}
	m.redo = nil
}

// forgetUntil drops the undo and redo steps recorded up to seq: they lead
// back to a selection before the one now saved.
func (m *Model) forgetUntil(seq int) {
	keep := func(s snapshot) bool { return s.seq <= seq }
	m.undo = slices.DeleteFunc(m.undo, keep)
	m.redo = slices.DeleteFunc(m.redo, keep)
}

// undoStep restores the selection before the last change.
func (m Model) undoStep() (tea.Model, tea.Cmd) {
	if len(m.undo) == 0 {
		m.setStatus("nothing to undo", toneDim)
		return m, nil
	}
	s := m.undo[len(m.undo)-1]
	m.undo = m.undo[:len(m.undo)-1]
	m.redo = append(m.redo, m.current(s))
	m.setStatus("undid "+s.label, toneAccent)
	return m.restore(s)
}

// redoStep applies the last undone change again.
func (m Model) redoStep() (tea.Model, tea.Cmd) {
	if len(m.redo) == 0 {
		m.setStatus("nothing to redo", toneDim)
		return m, nil
	}
	s := m.redo[len(m.redo)-1]
	m.redo = m.redo[:len(m.redo)-1]
	m.undo = append(m.undo, m.current(s))
	m.setStatus("redid "+s.label, toneAccent)
	return m.restore(s)
}

// current is the selection now, labelled like the step it swaps with.
func (m Model) current(s snapshot) snapshot {
	c := m.snap()
	c.label, c.key, c.hasKey, c.seq = s.label, s.key, s.hasKey, s.seq
	return c
}

// restore puts the selection back to s and the cursor on the row the step
// acted on when the current tab shows it. CLIs ticked again look up their
// releases as a fresh tick would.
func (m Model) restore(s snapshot) (tea.Model, tea.Cmd) {
	hold := m.holdCursor()
	for name := range s.draft.CLIs {
		if _, ok := m.draft.CLIs[name]; !ok {
			m.justTicked = append(m.justTicked, name)
		}
	}
	m.draft = cloneConfig(s.draft)
	m.unticked = maps.Clone(s.unticked)
	if m.unticked == nil {
		m.unticked = map[itemKey]bool{}
	}
	m.stash = cloneStash(s.stash)
	m.invalidate()
	hold()
	if s.hasKey {
		for i, r := range m.filtered(m.tab) {
			if r.key == s.key {
				m.cursor[m.tab] = i
				break
			}
		}
	}
	m.scroll()
	return m.checkTicked()
}
