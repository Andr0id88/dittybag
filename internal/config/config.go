package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/Andr0id88/dittybag/internal/version"
)

// ErrInvalid is wrapped by every error caused by bad config content.
var ErrInvalid = errors.New("invalid config")

// Config is the on-disk dittybag configuration.
type Config struct {
	Version int               `yaml:"version"`
	BinDir  string            `yaml:"binDir,omitempty"`
	CLIs    map[string]Policy `yaml:"clis,omitempty"`
	Krew    KrewConfig        `yaml:"krew,omitempty"`
	Helm    HelmConfig        `yaml:"helm,omitempty"`
}

// KrewConfig lists wanted krew plugins.
type KrewConfig struct {
	Plugins []string `yaml:"plugins,omitempty"`
}

// HelmConfig lists wanted helm repos and plugins (name -> URL).
type HelmConfig struct {
	Repos   map[string]string `yaml:"repos,omitempty"`
	Plugins map[string]string `yaml:"plugins,omitempty"`
}

// Default is the starter config for an empty machine.
func Default() *Config {
	c := &Config{Version: 1, CLIs: map[string]Policy{}}
	for _, n := range []string{"kubectl", "helm", "k9s", "kubectx"} {
		c.CLIs[n] = Policy{Kind: TrackLatest}
	}
	return c
}

func policyErr(node *yaml.Node, format string, args ...any) error {
	return fmt.Errorf("line %d: %s: %w", node.Line, fmt.Sprintf(format, args...), ErrInvalid)
}

// UnmarshalYAML decodes {pin: "x.y.z"}, {track: "x.y"} or {track: latest}.
func (p *Policy) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.MappingNode {
		return policyErr(node, "policy must be a mapping with pin or track")
	}
	var pin, track string
	var havePin, haveTrack bool
	for i := 0; i+1 < len(node.Content); i += 2 {
		k, v := node.Content[i], node.Content[i+1]
		switch k.Value {
		case "pin":
			pin, havePin = v.Value, true
		case "track":
			track, haveTrack = v.Value, true
		default:
			return policyErr(k, "unknown policy key %q", k.Value)
		}
	}
	switch {
	case havePin && haveTrack:
		return policyErr(node, "policy sets both pin and track")
	case havePin:
		// Only the plain form: no tag prefix or build metadata.
		v, err := version.Parse(pin)
		if err != nil || v.String() != strings.TrimPrefix(pin, "v") {
			return policyErr(node, "bad pin %q, want MAJOR.MINOR.PATCH[-PRERELEASE]", pin)
		}
		*p = Policy{Kind: Pin, Pin: v}
	case haveTrack:
		if track == "latest" {
			*p = Policy{Kind: TrackLatest}
			return nil
		}
		maj, min, ok := strings.Cut(track, ".")
		a, errA := strconv.Atoi(maj)
		b, errB := strconv.Atoi(min)
		if !ok || errA != nil || errB != nil || a < 0 || b < 0 {
			return policyErr(node, "bad track %q, want MAJOR.MINOR or latest", track)
		}
		*p = Policy{Kind: TrackMinor, Major: a, Minor: b}
	default:
		return policyErr(node, "policy needs pin or track")
	}
	return nil
}

// MarshalYAML encodes the policy in flow style.
func (p Policy) MarshalYAML() (any, error) {
	var key, val string
	style := yaml.DoubleQuotedStyle
	switch p.Kind {
	case Pin:
		key, val = "pin", p.Pin.String()
	case TrackMinor:
		key, val = "track", fmt.Sprintf("%d.%d", p.Major, p.Minor)
	case TrackLatest:
		key, val, style = "track", "latest", 0
	default:
		return nil, fmt.Errorf("unknown policy kind %d", p.Kind)
	}
	return &yaml.Node{Kind: yaml.MappingNode, Style: yaml.FlowStyle, Content: []*yaml.Node{
		{Kind: yaml.ScalarNode, Tag: "!!str", Value: key},
		{Kind: yaml.ScalarNode, Tag: "!!str", Value: val, Style: style},
	}}, nil
}

// rawConfig decodes policies as nodes so errors can name the key.
type rawConfig struct {
	Version int                  `yaml:"version"`
	BinDir  string               `yaml:"binDir"`
	CLIs    map[string]yaml.Node `yaml:"clis"`
	Krew    KrewConfig           `yaml:"krew"`
	Helm    HelmConfig           `yaml:"helm"`
}

// Load reads and decodes the config at path. A missing file yields an error
// wrapping fs.ErrNotExist; bad content wraps ErrInvalid.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var raw rawConfig
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&raw); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%s: %v: %w", path, err, ErrInvalid)
	}
	c := &Config{Version: raw.Version, BinDir: raw.BinDir, Krew: raw.Krew, Helm: raw.Helm}
	if raw.CLIs != nil {
		c.CLIs = make(map[string]Policy, len(raw.CLIs))
		for name, n := range raw.CLIs {
			var p Policy
			if err := p.UnmarshalYAML(&n); err != nil {
				return nil, fmt.Errorf("%s: clis.%s: %w", path, name, err)
			}
			c.CLIs[name] = p
		}
	}
	return c, nil
}

// Save writes c to path atomically (a unique temp file in the same
// directory, then rename), creating the
// parent directory. A symlinked path (dotfiles managed with stow) stays a
// symlink: the file it points to is replaced instead.
func Save(path string, c *Config) error {
	data, err := yaml.Marshal(c)
	if err != nil {
		return err
	}
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	} else if fi, lerr := os.Lstat(path); lerr == nil && fi.Mode()&os.ModeSymlink != 0 {
		// A dangling link (stow before the first save): write its target.
		target, err := os.Readlink(path)
		if err != nil {
			return err
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(path), target)
		}
		path = target
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".config-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	fail := func(err error) error {
		f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if _, err := f.Write(data); err != nil {
		return fail(err)
	}
	if err := f.Chmod(0o644); err != nil {
		return fail(err)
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

// Equal reports whether a and b hold the same configuration, as they would
// be saved: an empty section equals a missing one and the order of krew
// plugins does not matter. nil (no config) equals only nil.
func Equal(a, b *Config) bool {
	if a == nil || b == nil {
		return a == b
	}
	norm := func(c *Config) *Config {
		n := *c
		n.Krew.Plugins = append([]string(nil), c.Krew.Plugins...)
		sort.Strings(n.Krew.Plugins)
		return &n
	}
	da, errA := yaml.Marshal(norm(a))
	db, errB := yaml.Marshal(norm(b))
	return errA == nil && errB == nil && bytes.Equal(da, db)
}

// Validate checks version, tool names (via known) and helm repo URLs. Errors
// name the offending key and wrap ErrInvalid.
func (c *Config) Validate(known func(tool string) bool) error {
	if c.Version != 1 {
		return fmt.Errorf("version %d is not supported (want 1): %w", c.Version, ErrInvalid)
	}
	names := make([]string, 0, len(c.CLIs))
	for n := range c.CLIs {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		if !known(n) {
			return fmt.Errorf("clis.%s: unknown tool: %w", n, ErrInvalid)
		}
	}
	repos := make([]string, 0, len(c.Helm.Repos))
	for n := range c.Helm.Repos {
		repos = append(repos, n)
	}
	sort.Strings(repos)
	for _, n := range repos {
		if c.Helm.Repos[n] == "" {
			return fmt.Errorf("helm.repos.%s: empty URL: %w", n, ErrInvalid)
		}
	}
	return nil
}
