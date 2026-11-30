// Package uiprefs keeps the interactive screen's preferences (theme,
// mouse) in ui.yaml beside config.yaml. They live in their own file
// because config.yaml is read by `dittybag sync`, and by older versions
// from cron, which reject keys they do not know.
package uiprefs

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"go.yaml.in/yaml/v3"
)

// Prefs are the saved preferences; zero values mean "not set".
type Prefs struct {
	Theme string
	Mouse *bool
	// extra keeps keys this version does not know, so saving does not
	// drop what a newer version wrote.
	extra map[string]any
}

// Load reads the preferences at path. A missing file is an error wrapping
// fs.ErrNotExist; a file that is not a mapping of known value types is an
// error too. Unknown keys are kept.
func Load(path string) (Prefs, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Prefs{}, err
	}
	var raw map[string]any
	if err := yaml.NewDecoder(bytes.NewReader(data)).Decode(&raw); err != nil && !errors.Is(err, io.EOF) {
		return Prefs{}, fmt.Errorf("%s: %v", path, err)
	}
	var p Prefs
	for k, v := range raw {
		switch k {
		case "theme":
			s, ok := v.(string)
			if !ok {
				return Prefs{}, fmt.Errorf("%s: theme must be a name", path)
			}
			p.Theme = s
		case "mouse":
			b, ok := v.(bool)
			if !ok {
				return Prefs{}, fmt.Errorf("%s: mouse must be true or false", path)
			}
			p.Mouse = &b
		default:
			if p.extra == nil {
				p.extra = map[string]any{}
			}
			p.extra[k] = v
		}
	}
	return p, nil
}

// Save writes p to path atomically: a temp file in the same directory,
// then a rename. The directory is created when missing.
func Save(path string, p Prefs) error {
	out := map[string]any{}
	for k, v := range p.extra {
		out[k] = v
	}
	if p.Theme != "" {
		out["theme"] = p.Theme
	}
	if p.Mouse != nil {
		out["mouse"] = *p.Mouse
	}
	data, err := yaml.Marshal(out)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".ui-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if _, err := f.Write(data); err != nil {
		f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Chmod(0o644); err != nil {
		f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
