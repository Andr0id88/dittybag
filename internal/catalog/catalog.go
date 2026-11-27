// Package catalog describes the supported CLIs: where their releases live,
// what the download asset is called per OS/arch, and how to verify it.
package catalog

import (
	"bytes"
	_ "embed"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"text/template"

	"go.yaml.in/yaml/v3"

	"github.com/Andr0id88/dittybag/internal/version"
)

//go:generate go run ./gen ../../README.md

//go:embed catalog.yaml
var catalogYAML []byte

// Checksum names where a tool's sha256 comes from. Exactly one field is set.
type Checksum struct {
	File string `yaml:"file"` // name of a sums file in the same release
	URL  string `yaml:"url"`  // per-asset sum URL
	// Format of the sums text: "" (GNU "<hex>  <name>" lines or a bare hash)
	// or "bsd" ("ALGO (name) = hex" lines; only SHA256 lines count).
	Format string `yaml:"format"`
}

// Tool is one catalog entry. Asset, URL, BinPath and Checksum fields are
// text/template strings.
type Tool struct {
	Name        string            `yaml:"name"`
	Description string            `yaml:"description"`
	Homepage    string            `yaml:"homepage"`
	Repo        string            `yaml:"repo"`
	Binaries    []string          `yaml:"binaries"`
	Asset       string            `yaml:"asset"`
	URL         string            `yaml:"url"`
	Archive     string            `yaml:"archive"`
	BinPath     string            `yaml:"binPath"`
	Checksum    Checksum          `yaml:"checksum"`
	OSMap       map[string]string `yaml:"osMap"`
	ArchMap     map[string]string `yaml:"archMap"`
	Unsupported []string          `yaml:"unsupported"`
	VersionArgs []string          `yaml:"versionArgs"`
	TagPrefix   string            `yaml:"tagPrefix"`
}

// Target is an OS/arch pair.
type Target struct{ OS, Arch string }

// Targets lists every platform dittybag builds for.
var Targets = []Target{{"linux", "amd64"}, {"linux", "arm64"}, {"darwin", "amd64"}, {"darwin", "arm64"}}

// Rendered is a tool resolved for one tag and target.
type Rendered struct {
	AssetName, URL, BinPath, SumURL string
	SumIsFile                       bool
	Format                          string // copied from Checksum.Format
}

// Catalog is the loaded set of tools.
type Catalog struct {
	tools []Tool
}

const defaultURL = "https://github.com/{{.Repo}}/releases/download/{{.Tag}}/{{.Asset}}"

// Load parses and validates the embedded catalog.
func Load() (*Catalog, error) {
	var doc struct {
		Tools []Tool `yaml:"tools"`
	}
	if err := yaml.Unmarshal(catalogYAML, &doc); err != nil {
		return nil, fmt.Errorf("parse catalog: %w", err)
	}
	seen := map[string]bool{}
	for i := range doc.Tools {
		t := &doc.Tools[i]
		if t.Name == "" || t.Repo == "" || t.Asset == "" {
			return nil, fmt.Errorf("catalog entry %d (%q): name, repo and asset are required", i, t.Name)
		}
		if seen[t.Name] {
			return nil, fmt.Errorf("catalog: duplicate tool %q", t.Name)
		}
		seen[t.Name] = true
		if (t.Checksum.File == "") == (t.Checksum.URL == "") {
			return nil, fmt.Errorf("catalog %s: exactly one of checksum.file or checksum.url must be set", t.Name)
		}
		if t.Checksum.Format != "" && t.Checksum.Format != "bsd" {
			return nil, fmt.Errorf("catalog %s: checksum.format must be empty or bsd, got %q", t.Name, t.Checksum.Format)
		}
		switch t.Archive {
		case "none", "tar.gz", "zip":
		default:
			return nil, fmt.Errorf("catalog %s: archive must be none, tar.gz or zip, got %q", t.Name, t.Archive)
		}
		if t.URL == "" {
			t.URL = defaultURL
		}
		if len(t.Binaries) == 0 {
			t.Binaries = []string{t.Name}
		}
	}
	slices.SortFunc(doc.Tools, func(a, b Tool) int { return strings.Compare(a.Name, b.Name) })
	return &Catalog{tools: doc.Tools}, nil
}

// Get returns the tool with the given name.
func (c *Catalog) Get(name string) (Tool, bool) {
	for _, t := range c.tools {
		if t.Name == name {
			return t, true
		}
	}
	return Tool{}, false
}

// Tools returns all tools sorted by name.
func (c *Catalog) Tools() []Tool { return slices.Clone(c.tools) }

// ByBinary returns the tool that installs the named binary.
func (c *Catalog) ByBinary(bin string) (Tool, bool) {
	for _, t := range c.tools {
		if slices.Contains(t.Binaries, bin) {
			return t, true
		}
	}
	return Tool{}, false
}

// Supports reports whether the tool has a build for tg.
func (t Tool) Supports(tg Target) bool {
	return !slices.Contains(t.Unsupported, tg.OS+"/"+tg.Arch)
}

type tmplData struct {
	Version, Tag, OS, Arch, Repo, Asset, URL string
}

var funcs = template.FuncMap{"pathescape": url.PathEscape}

func render(name, text string, d tmplData) (string, error) {
	tpl, err := template.New(name).Funcs(funcs).Option("missingkey=error").Parse(text)
	if err != nil {
		return "", err
	}
	var b bytes.Buffer
	if err := tpl.Execute(&b, d); err != nil {
		return "", err
	}
	return b.String(), nil
}

// Render resolves the tool's asset, URL, binary path and checksum location for
// a release tag exactly as GitHub lists it (including any TagPrefix).
func (t Tool) Render(tag string, tg Target) (Rendered, error) {
	if !t.Supports(tg) {
		return Rendered{}, fmt.Errorf("%s: unsupported target %s/%s", t.Name, tg.OS, tg.Arch)
	}
	v, err := version.Parse(tag)
	if err != nil {
		return Rendered{}, fmt.Errorf("%s: bad tag %q: %w", t.Name, tag, err)
	}
	osName, arch := tg.OS, tg.Arch
	if m, ok := t.OSMap[osName]; ok {
		osName = m
	}
	if m, ok := t.ArchMap[arch]; ok {
		arch = m
	}
	d := tmplData{Version: v.String(), Tag: tag, OS: osName, Arch: arch, Repo: t.Repo}
	r := Rendered{Format: t.Checksum.Format}
	steps := []struct {
		name, text string
		set        func(string)
	}{
		{"asset", t.Asset, func(s string) { d.Asset = s; r.AssetName = s }},
		{"url", t.URL, func(s string) { d.URL = s; r.URL = s }},
		{"binPath", t.BinPath, func(s string) { r.BinPath = s }},
	}
	for _, s := range steps {
		out, err := render(s.name, s.text, d)
		if err != nil {
			return Rendered{}, fmt.Errorf("%s: render %s: %w", t.Name, s.name, err)
		}
		s.set(out)
	}
	if t.Checksum.File != "" {
		f, err := render("checksum.file", t.Checksum.File, d)
		if err != nil {
			return Rendered{}, fmt.Errorf("%s: render checksum.file: %w", t.Name, err)
		}
		r.SumIsFile = true
		r.SumURL = fmt.Sprintf("https://github.com/%s/releases/download/%s/%s", t.Repo, url.PathEscape(tag), f)
	} else {
		r.SumURL, err = render("checksum.url", t.Checksum.URL, d)
		if err != nil {
			return Rendered{}, fmt.Errorf("%s: render checksum.url: %w", t.Name, err)
		}
	}
	return r, nil
}
