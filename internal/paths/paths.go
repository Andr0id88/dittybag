// Package paths resolves the directories dittybag reads and writes.
package paths

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// Paths holds every directory dittybag touches.
type Paths struct {
	Home, Config, Data, Cache, State, Bin, KrewRoot string
}

// Resolve computes Paths from the environment. getenv is injected for tests.
func Resolve(getenv func(string) string) (Paths, error) {
	home := getenv("HOME")
	if home == "" {
		return Paths{}, errors.New("HOME is not set")
	}
	xdg := func(envKey, fallback string) string {
		base := getenv(envKey)
		if !filepath.IsAbs(base) { // XDG: relative values are invalid; cron's cwd is unpredictable
			base = filepath.Join(home, fallback)
		}
		return filepath.Join(base, "dittybag")
	}
	krew := getenv("KREW_ROOT")
	if krew == "" {
		krew = filepath.Join(home, ".krew")
	}
	return Paths{
		Home:     home,
		Config:   xdg("XDG_CONFIG_HOME", ".config"),
		Data:     xdg("XDG_DATA_HOME", ".local/share"),
		Cache:    xdg("XDG_CACHE_HOME", ".cache"),
		State:    xdg("XDG_STATE_HOME", ".local/state"),
		Bin:      filepath.Join(home, ".local", "bin"),
		KrewRoot: krew,
	}, nil
}

// ConfigFile is the path of config.yaml.
func (p Paths) ConfigFile() string { return filepath.Join(p.Config, "config.yaml") }

// UIFile is the path of ui.yaml, the interactive screen's preferences. It
// is a file of its own: config.yaml is read by sync and by older versions,
// which reject keys they do not know.
func (p Paths) UIFile() string { return filepath.Join(p.Config, "ui.yaml") }

// ToolDir is the directory holding one installed version of a tool.
func (p Paths) ToolDir(tool, version string) string {
	return filepath.Join(p.Data, "tools", tool, version)
}

// TempDir creates a temp dir under <Cache>/tmp, never the system temp dir.
func (p Paths) TempDir(prefix string) (string, error) {
	base := filepath.Join(p.Cache, "tmp")
	if err := os.MkdirAll(base, 0o755); err != nil {
		return "", err
	}
	return os.MkdirTemp(base, prefix)
}

// WithBin returns a copy with the bin dir replaced; "" keeps the default and
// "~" or a leading "~/" expands to Home.
func (p Paths) WithBin(dir string) Paths {
	if dir == "" {
		return p
	}
	if dir == "~" {
		dir = p.Home
	} else if strings.HasPrefix(dir, "~/") {
		dir = filepath.Join(p.Home, dir[2:])
	}
	if !filepath.IsAbs(dir) { // cron's cwd is unpredictable
		dir = filepath.Join(p.Home, dir)
	}
	p.Bin = dir
	return p
}
