// Package helm drives the helm CLI for repos and plugins (helm 3 and 4).
// It never talks to a cluster: only repo and plugin subcommands are used.
package helm

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/Andr0id88/dittybag/internal/runner"
)

// Helm runs a helm binary.
type Helm struct {
	R   runner.Runner
	Bin string
}

func (h Helm) run(ctx context.Context, args ...string) (stdout, stderr string, err error) {
	o, e, err := h.R.Run(ctx, nil, h.Bin, args...)
	return string(o), string(e), err
}

func (h Helm) do(ctx context.Context, args ...string) error {
	if _, _, err := h.run(ctx, args...); err != nil {
		return fmt.Errorf("helm %s: %w", strings.Join(args[:min(2, len(args))], " "), err)
	}
	return nil
}

// Repos returns configured repos, name to URL. helm exits non-zero with
// "no repositories to show" when none exist, which is an empty map; any
// other failure is an error.
func (h Helm) Repos(ctx context.Context) (map[string]string, error) {
	out, errOut, err := h.run(ctx, "repo", "list", "-o", "json")
	if err != nil {
		if strings.Contains(errOut, "no repositories to show") {
			return map[string]string{}, nil
		}
		return nil, fmt.Errorf("helm repo list: %w", err)
	}
	var items []struct{ Name, URL string }
	if err := json.Unmarshal([]byte(out), &items); err != nil {
		return nil, fmt.Errorf("helm repo list: decode: %w", err)
	}
	res := make(map[string]string, len(items))
	for _, it := range items {
		res[it.Name] = it.URL
	}
	return res, nil
}

// AddRepo adds (or updates) a repo.
func (h Helm) AddRepo(ctx context.Context, name, url string) error {
	return h.do(ctx, "repo", "add", name, url, "--force-update")
}

// RemoveRepo removes a repo.
func (h Helm) RemoveRepo(ctx context.Context, name string) error {
	return h.do(ctx, "repo", "remove", name)
}

// UpdateRepos refreshes all repo indexes.
func (h Helm) UpdateRepos(ctx context.Context) error { return h.do(ctx, "repo", "update") }

var colSplit = regexp.MustCompile(`\t+|\s{2,}`)

func cells(line string) []string {
	return colSplit.Split(strings.TrimSpace(line), -1)
}

// Plugins returns installed plugins, name to version. Helm 3 prints
// NAME VERSION DESCRIPTION and helm 4 adds more columns, so NAME and VERSION
// are located in the header row.
func (h Helm) Plugins(ctx context.Context) (map[string]string, error) {
	out, _, err := h.run(ctx, "plugin", "list")
	if err != nil {
		return nil, fmt.Errorf("helm plugin list: %w", err)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	hdr := cells(lines[0])
	ni, vi := slices.Index(hdr, "NAME"), slices.Index(hdr, "VERSION")
	if ni < 0 || vi < 0 {
		return nil, fmt.Errorf("helm plugin list: unexpected header %q", lines[0])
	}
	res := map[string]string{}
	for _, line := range lines[1:] {
		if strings.TrimSpace(line) == "" {
			continue
		}
		c := cells(line)
		if len(c) <= max(ni, vi) {
			return nil, fmt.Errorf("helm plugin list: cannot parse row %q", line)
		}
		res[c[ni]] = c[vi]
	}
	return res, nil
}

func (h Helm) isV4(ctx context.Context) (bool, error) {
	out, _, err := h.run(ctx, "version", "--short")
	if err != nil {
		return false, fmt.Errorf("helm version: %w", err)
	}
	return strings.HasPrefix(strings.TrimSpace(out), "v4"), nil
}

// InstallPlugin installs a plugin from a URL. Helm 4 verifies plugin
// provenance by default, which git-sourced plugins cannot satisfy, so
// --verify=false is passed for v4 only.
func (h Helm) InstallPlugin(ctx context.Context, url string) error {
	v4, err := h.isV4(ctx)
	if err != nil {
		return err
	}
	args := []string{"plugin", "install"}
	if v4 {
		args = append(args, "--verify=false")
	}
	return h.do(ctx, append(args, url)...)
}

// UpdatePlugin updates one plugin.
func (h Helm) UpdatePlugin(ctx context.Context, name string) error {
	return h.do(ctx, "plugin", "update", name)
}

// UninstallPlugin removes one plugin.
func (h Helm) UninstallPlugin(ctx context.Context, name string) error {
	return h.do(ctx, "plugin", "uninstall", name)
}
