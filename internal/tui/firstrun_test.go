package tui

import (
	"errors"
	"strings"
	"testing"
)

// The welcome is shown once: dismissing it records that, and a start
// after that (still nothing saved) goes straight to the CLIs tab.
func TestWelcomeOnce(t *testing.T) {
	d, st := kubectlInstalled(t)
	d.FirstRun, d.Catalog = true, testCatalog(t)
	calls := 0
	d.SaveWelcomeSeen = func() error { calls++; return nil }
	m := New(d)
	if m.mode != modeWelcome {
		t.Fatalf("first start: mode %v", m.mode)
	}
	m = pressDrive(t, update(t, m, stateMsg{st: st}), "enter")
	if m.mode != modeBrowse || m.tab != tabCLIs || calls != 1 {
		t.Fatalf("after the welcome: mode %v tab %d saves %d", m.mode, m.tab, calls)
	}
	d.WelcomeSeen = true
	m = New(d)
	if m.mode != modeBrowse || m.tab != tabCLIs {
		t.Fatalf("second start: mode %v tab %d", m.mode, m.tab)
	}
	// The reminder still says nothing is saved.
	if v := plain(view(newTestModel(t, d, st))); !strings.Contains(v, "Nothing saved yet") {
		t.Fatalf("no reminder:\n%s", v)
	}
}

// A ui.yaml that cannot be written only costs a note.
func TestWelcomeSeenSaveFails(t *testing.T) {
	d, st := kubectlInstalled(t)
	d.FirstRun, d.Catalog = true, testCatalog(t)
	d.SaveWelcomeSeen = func() error { return errors.New("read-only file system") }
	m := pressDrive(t, update(t, New(d), stateMsg{st: st}), "enter")
	if m.mode != modeBrowse || m.tone != toneWarn || !strings.Contains(m.status, "read-only file system") {
		t.Fatalf("mode %v status %q", m.mode, m.status)
	}
}

func TestHomeSaysNothingSaved(t *testing.T) {
	d, st := kubectlInstalled(t)
	d.FirstRun, d.WelcomeSeen = true, true
	m := newTestModel(t, d, st)
	found := false
	for _, s := range m.homeSteps() {
		if s.text == "Nothing saved yet: press s to apply or w to keep your selection" {
			found = true
		}
	}
	if !found {
		t.Fatalf("steps %+v", m.homeSteps())
	}
}
