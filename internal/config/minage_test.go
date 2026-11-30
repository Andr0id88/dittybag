package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMinAgeParse(t *testing.T) {
	for body, want := range map[string]time.Duration{
		"":                 0,
		"minAge: 0\n":      0,
		"minAge: 3d\n":     72 * time.Hour,
		"minAge: 36h\n":    36 * time.Hour,
		"minAge: 365d\n":   365 * 24 * time.Hour,
		"minAge: \"2d\"\n": 48 * time.Hour,
		"minAge:\n":        0, // a bare key is off, like an absent one
		"minAge: ~\n":      0,
	} {
		c, err := Load(writeFile(t, "version: 1\n"+body))
		if err != nil || time.Duration(c.MinAge) != want {
			t.Errorf("%q: %v, %v", body, c, err)
		}
	}
}

func TestMinAgeBad(t *testing.T) {
	for _, v := range []string{"3w", "-1d", "abc", "3", "366d", "8761h", "1.5d", "3 d", "{a: 1}"} {
		_, err := Load(writeFile(t, "version: 1\nclis:\n  k9s: {track: latest}\nminAge: "+v+"\n"))
		if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "minAge") || !strings.Contains(err.Error(), "line 4") {
			t.Errorf("%q: %v", v, err)
		}
	}
}

// Off is not written, so configs stay readable by older kgear versions;
// a set value is written in the form it was given in.
func TestMinAgeSave(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.yaml")
	c := &Config{Version: 1}
	if err := Save(p, c); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); strings.Contains(string(b), "minAge") {
		t.Fatalf("off written:\n%s", b)
	}
	for in, out := range map[time.Duration]string{72 * time.Hour: "minAge: 3d", 36 * time.Hour: "minAge: 36h"} {
		c.MinAge = Age(in)
		if err := Save(p, c); err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(p)
		if !strings.Contains(string(b), out+"\n") {
			t.Fatalf("%v written as:\n%s", in, b)
		}
		back, err := Load(p)
		if err != nil || back.MinAge != c.MinAge {
			t.Fatalf("round trip %v: %v %v", in, back, err)
		}
	}
}

func TestMinAgeString(t *testing.T) {
	for in, want := range map[time.Duration]string{72 * time.Hour: "3d", 36 * time.Hour: "36h", 0: "0"} {
		if got := Age(in).String(); got != want {
			t.Errorf("%v: %q", in, got)
		}
	}
}
