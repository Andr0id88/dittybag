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
	p.Theme = "dittybag"
	if err := Save(path, p); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	if !strings.Contains(string(data), "future:") || !strings.Contains(string(data), "theme: dittybag") {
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
