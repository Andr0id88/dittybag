package cmd

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/Andr0id88/kgear/internal/tui"
)

// Two starts with no config and one ui.yaml: the welcome once, then the
// honest start message.
func TestWelcomeShownOnce(t *testing.T) {
	d := testDeps(t, k9sLatest, &fakeSrc{})
	if err := os.Remove(d.Paths.ConfigFile()); err != nil {
		t.Fatal(err)
	}
	getenv := func(string) string { return "" }
	ui, err := uiSettings(d.Paths.UIFile(), "", false, getenv)
	if err != nil || ui.welcomeSeen {
		t.Fatalf("first start: %+v %v", ui, err)
	}
	if got := startMessage(ui.welcomeSeen); got != "First run: looking for tools already on this machine..." {
		t.Fatalf("first message %q", got)
	}
	td := withUI(tuiDepsEnv(context.Background(), d, true, nil, getenv), ui, d.Paths.UIFile())
	if !strings.Contains(tui.New(td).View().Content, "press any key to continue") {
		t.Fatal("no welcome on the first start")
	}
	if err := td.SaveWelcomeSeen(); err != nil {
		t.Fatal(err)
	}
	ui, err = uiSettings(d.Paths.UIFile(), "", false, getenv)
	if err != nil || !ui.welcomeSeen {
		t.Fatalf("second start: %+v %v", ui, err)
	}
	if got := startMessage(ui.welcomeSeen); got != "No saved selection yet: looking for tools on this machine..." {
		t.Fatalf("second message %q", got)
	}
	td = withUI(tuiDepsEnv(context.Background(), d, true, nil, getenv), ui, d.Paths.UIFile())
	if strings.Contains(tui.New(td).View().Content, "press any key to continue") {
		t.Fatal("welcome again")
	}
	// The theme saved meanwhile survives, and the other way round.
	if err := saveTheme(d.Paths.UIFile())("mono"); err != nil {
		t.Fatal(err)
	}
	if ui, _ := uiSettings(d.Paths.UIFile(), "", false, getenv); !ui.welcomeSeen || ui.theme != "mono" {
		t.Fatalf("prefs lost: %+v", ui)
	}
}

// Recording the welcome fails when ui.yaml cannot be written; that is an
// error for the TUI to show, never a crash.
func TestSaveWelcomeSeenUnwritable(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "ui.yaml")
	if err := os.Mkdir(path, 0o755); err != nil { // a directory in the way
		t.Fatal(err)
	}
	if err := saveWelcomeSeen(path)(); err == nil {
		t.Fatal("no error")
	}
}

// Quitting with no config on disk says how to keep the selection.
func TestExitHintNothingSaved(t *testing.T) {
	d, _, env := shadowFixture(t)
	getenv := func(k string) string { return env[k] }
	if err := os.Remove(d.Paths.ConfigFile()); err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	printExitHint(&b, d, d.Cfg, getenv)
	want := "Nothing was saved. Run kgear and press w to keep this selection, or s to apply it.\n" +
		"Old copies still shadow managed tools: run kgear takeover\n"
	if b.String() != want {
		t.Fatalf("hint %q", b.String())
	}
}

// Leaving through q or ctrl+c on the welcome records it too, from the
// final model after the program ended.
func TestQuitFromWelcomeRecordsIt(t *testing.T) {
	d := testDeps(t, k9sLatest, &fakeSrc{})
	getenv := func(string) string { return "" }
	path := d.Paths.UIFile()
	ui, _ := uiSettings(path, "", false, getenv)
	m := tui.New(withUI(tuiDepsEnv(context.Background(), d, true, nil, getenv), ui, path))
	final, _ := m.Update(tea.KeyPressMsg{Code: 'q', Text: "q"})
	recordWelcome(final, path)
	if ui, _ := uiSettings(path, "", false, getenv); !ui.welcomeSeen {
		t.Fatal("quitting from the welcome did not record it")
	}
	// A start without the welcome writes nothing.
	other := filepath.Join(t.TempDir(), "ui.yaml")
	d2 := testDeps(t, k9sLatest, &fakeSrc{})
	recordWelcome(tui.New(tuiDepsEnv(context.Background(), d2, false, nil, getenv)), other)
	if _, err := os.Stat(other); err == nil {
		t.Fatal("ui.yaml written without a welcome")
	}
}

// Theme and welcome saves run off the UI loop at the same time; neither
// may lose the other's write.
func TestUIFileSavesSerialised(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ui.yaml")
	getenv := func(string) string { return "" }
	for i := range 100 {
		if err := os.WriteFile(path, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 2)
		go func() { done <- saveTheme(path)("mono") }()
		go func() { done <- saveWelcomeSeen(path)() }()
		for range 2 {
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		}
		if ui, err := uiSettings(path, "", false, getenv); err != nil || ui.theme != "mono" || !ui.welcomeSeen {
			t.Fatalf("round %d: lost a write: %+v %v", i, ui, err)
		}
	}
}
