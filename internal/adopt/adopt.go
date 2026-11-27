// Package adopt builds the first-run config from what is already installed,
// so dittybag reflects the machine instead of showing an empty list.
package adopt

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"time"

	"github.com/Andr0id88/dittybag/internal/catalog"
	"github.com/Andr0id88/dittybag/internal/config"
	"github.com/Andr0id88/dittybag/internal/helm"
	"github.com/Andr0id88/dittybag/internal/krew"
	"github.com/Andr0id88/dittybag/internal/runner"
)

// versionTimeout bounds each tool's version command so a hung tool cannot
// hang first run.
var versionTimeout = 5 * time.Second

var versionRe = regexp.MustCompile(`v?(\d+)\.(\d+)\.(\d+)`)

// detect runs the tool's version command and returns major and minor of the
// first version found in stdout, then stderr.
func detect(ctx context.Context, r runner.Runner, path string, args []string) (major, minor int, ok bool) {
	ctx, cancel := context.WithTimeout(ctx, versionTimeout)
	defer cancel()
	stdout, stderr, err := r.Run(ctx, nil, path, args...)
	if err != nil {
		return 0, 0, false
	}
	for _, out := range [][]byte{stdout, stderr} {
		if m := versionRe.FindSubmatch(out); m != nil {
			major, _ = strconv.Atoi(string(m[1]))
			minor, _ = strconv.Atoi(string(m[2]))
			if major == 0 && minor == 0 {
				// Source builds print v0.0.0+unknown; no 0.0.x release exists,
				// so tracking it would fail every sync.
				return 0, 0, false
			}
			return major, minor, true
		}
	}
	return 0, 0, false
}

// Adopt returns a config describing the machine and the sorted list of what
// was adopted ("cli:kubectl", "krew:neat", "helm-repo:x", "helm-plugin:y").
// CLIs are adopted as track "<major>.<minor>", never latest, so the first
// sync cannot jump versions. k or h may be nil when the binary is absent.
// Listing failures are returned: first run must not show a falsely empty
// machine. With nothing found, config.Default() is returned.
func Adopt(ctx context.Context, cat *catalog.Catalog, r runner.Runner, lookPath func(string) (string, error), k *krew.Krew, h *helm.Helm) (*config.Config, []string, error) {
	cfg := &config.Config{Version: 1, CLIs: map[string]config.Policy{}}
	var adopted []string

	for _, t := range cat.Tools() { // sorted by name
		if _, done := cfg.CLIs[t.Name]; done || len(t.Binaries) == 0 {
			continue
		}
		path, err := lookPath(t.Binaries[0])
		if err != nil {
			continue
		}
		major, minor, ok := detect(ctx, r, path, t.VersionArgs)
		if !ok {
			continue
		}
		cfg.CLIs[t.Name] = config.Policy{Kind: config.TrackMinor, Major: major, Minor: minor}
		adopted = append(adopted, "cli:"+t.Name)
	}

	if k != nil {
		plugins, err := k.List(ctx)
		if err != nil {
			return nil, nil, fmt.Errorf("adopt krew plugins: %w", err)
		}
		for name := range plugins {
			if name == "krew" {
				continue
			}
			cfg.Krew.Plugins = append(cfg.Krew.Plugins, name)
			adopted = append(adopted, "krew:"+name)
		}
		sort.Strings(cfg.Krew.Plugins)
	}

	if h != nil {
		repos, err := h.Repos(ctx)
		if err != nil {
			return nil, nil, fmt.Errorf("adopt helm repos: %w", err)
		}
		for name, url := range repos {
			if cfg.Helm.Repos == nil {
				cfg.Helm.Repos = map[string]string{}
			}
			cfg.Helm.Repos[name] = url
			adopted = append(adopted, "helm-repo:"+name)
		}
		plugins, err := h.Plugins(ctx)
		if err != nil {
			return nil, nil, fmt.Errorf("adopt helm plugins: %w", err)
		}
		for name := range plugins {
			if cfg.Helm.Plugins == nil {
				cfg.Helm.Plugins = map[string]string{}
			}
			cfg.Helm.Plugins[name] = "" // URL unknown: keep, update only
			adopted = append(adopted, "helm-plugin:"+name)
		}
	}

	if len(adopted) == 0 {
		return config.Default(), nil, nil
	}
	sort.Strings(adopted)
	return cfg, adopted, nil
}
