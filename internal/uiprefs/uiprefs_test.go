package uiprefs

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "ui.yaml")
	on := false
	if err := Save(path, Prefs{Theme: "mono", Mouse: &on}); err != nil {
		t.Fatal(err)
	}
	p, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if p.Theme != "mono" || p.Mouse == nil || *p.Mouse {
		t.Fatalf("got %+v", p)
	}
	// No mouse key when unset.
	if err := Save(path, Prefs{Theme: "terminal"}); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	if strings.Contains(string(data), "mouse") {
		t.Fatalf("unset mouse written:\n%s", data)
	}
	if p, err = Load(path); err != nil || p.Theme != "terminal" || p.Mouse != nil {
		t.Fatalf("got %+v %v", p, err)
	}
	// No temp files are left behind.
	ents, _ := os.ReadDir(filepath.Dir(path))
	if len(ents) != 1 {
		t.Fatalf("%d files in the dir", len(ents))
	}
}

func TestMissingFile(t *testing.T) {
	p, err := Load(filepath.Join(t.TempDir(), "ui.yaml"))
	if !errors.Is(err, fs.ErrNotExist) || p.Theme != "" || p.Mouse != nil {
		t.Fatalf("got %+v %v", p, err)
	}
}

// Keys written by a newer version are kept when this one saves.
func TestUnknownKeysTolerated(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ui.yaml")
	if err := os.WriteFile(path, []byte("theme: mono\nfuture: [1, 2]\nmouse: true\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	p, err := Load(path)
	if err != nil || p.Theme != "mono" || p.Mouse == nil || !*p.Mouse {
		t.Fatalf("got %+v %v", p, err)
	}
	p.Theme = "kgear"
	if err := Save(path, p); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	if !strings.Contains(string(data), "future:") || !strings.Contains(string(data), "theme: kgear") {
		t.Fatalf("saved:\n%s", data)
	}
}

func TestBrokenFile(t *testing.T) {
	for _, body := range []string{"theme: [", "theme: [a]\n", "mouse: maybe\n", "- a\n- b\n"} {
		path := filepath.Join(t.TempDir(), "ui.yaml")
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(path); err == nil || errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("%q: err %v", body, err)
		}
	}
	// An empty file is no preference.
	path := filepath.Join(t.TempDir(), "ui.yaml")
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if p, err := Load(path); err != nil || p.Theme != "" {
		t.Fatalf("empty: %+v %v", p, err)
	}
}

// A ui.yaml managed as a symlink (dotfiles) stays a link; the file it
// points to is replaced.
func TestSaveKeepsSymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "dotfiles", "ui.yaml")
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("theme: mono\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "cfg", "ui.yaml")
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if err := Save(link, Prefs{Theme: "terminal"}); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("link replaced: %v %v", fi, err)
	}
	if data, _ := os.ReadFile(target); !strings.Contains(string(data), "theme: terminal") {
		t.Fatalf("target: %q", data)
	}
}

// A dangling link (stow before the first save) gets its target written.
func TestSaveDanglingSymlink(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(dir, "cfg", "ui.yaml")
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../dotfiles/ui.yaml", link); err != nil {
		t.Fatal(err)
	}
	if err := Save(link, Prefs{Theme: "mono"}); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("link replaced: %v %v", fi, err)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "dotfiles", "ui.yaml")); err != nil || !strings.Contains(string(data), "theme: mono") {
		t.Fatalf("target: %q %v", data, err)
	}
}

// welcomeSeen is kept, and not written until it is set.
func TestWelcomeSeen(t *testing.T) {
	p := filepath.Join(t.TempDir(), "ui.yaml")
	if err := Save(p, Prefs{Theme: "mono"}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); strings.Contains(string(b), "welcome") {
		t.Fatalf("written unset:\n%s", b)
	}
	if err := Save(p, Prefs{Theme: "mono", WelcomeSeen: true}); err != nil {
		t.Fatal(err)
	}
	got, err := Load(p)
	if err != nil || !got.WelcomeSeen || got.Theme != "mono" {
		t.Fatalf("%+v %v", got, err)
	}
	if err := os.WriteFile(p, []byte("welcomeSeen: yes please\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(p); err == nil {
		t.Fatal("bad welcomeSeen accepted")
	}
}
