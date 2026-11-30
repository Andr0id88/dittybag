// Package krew drives the krew kubectl plugin manager. krew never touches a
// cluster; every call goes through a runner.Runner (Guarded in production).
package krew

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/Andr0id88/dittybag/internal/catalog"
	"github.com/Andr0id88/dittybag/internal/fetch"
	"github.com/Andr0id88/dittybag/internal/github"
	"github.com/Andr0id88/dittybag/internal/paths"
	"github.com/Andr0id88/dittybag/internal/runner"
)

const repo = "kubernetes-sigs/krew"

// downloadBase is where release assets are fetched from; tests override it.
var downloadBase = "https://github.com"

// Krew runs krew through a managed kubectl.
type Krew struct {
	R       runner.Runner
	Root    string // KREW_ROOT
	Kubectl string // absolute path of the kubectl to use
}

// Env is the environment krew needs: its bin dir and kubectl's dir on PATH
// (kubectl resolves plugins via PATH, cron's PATH has neither) and KREW_ROOT.
func (k Krew) Env() []string {
	return []string{
		"PATH=" + filepath.Join(k.Root, "bin") + ":" + filepath.Dir(k.Kubectl) + ":" + os.Getenv("PATH"),
		"KREW_ROOT=" + k.Root,
	}
}

// Present reports whether krew is installed under Root.
func (k Krew) Present() bool {
	_, err := os.Stat(filepath.Join(k.Root, "bin", "kubectl-krew"))
	return err == nil
}

func (k Krew) run(ctx context.Context, args ...string) (string, error) {
	out, _, err := k.R.Run(ctx, k.Env(), k.Kubectl, append([]string{"krew"}, args...)...)
	return string(out), err
}

// Bootstrap installs krew itself: it downloads the krew release asset for
// tg, verifies it against the published sha256, extracts it into a temp dir
// under the cache, runs `krew install krew` with KREW_ROOT set and removes
// the temp dir.
func Bootstrap(ctx context.Context, p paths.Paths, gh *github.Client, hc *http.Client, r runner.Runner, tg catalog.Target) error {
	rel, err := gh.Latest(ctx, repo)
	if err != nil {
		return fmt.Errorf("krew bootstrap: %w", err)
	}
	bin := fmt.Sprintf("krew-%s_%s", tg.OS, tg.Arch)
	asset := bin + ".tar.gz"
	url := fmt.Sprintf("%s/%s/releases/download/%s/%s", downloadBase, repo, rel.Tag, asset)
	tmp, err := p.TempDir("krew-")
	if err != nil {
		return fmt.Errorf("krew bootstrap: %w", err)
	}
	defer os.RemoveAll(tmp)

	want, err := fetch.ExpectedSum(ctx, hc, catalog.Rendered{AssetName: asset, SumURL: url + ".sha256"})
	if err != nil {
		return fmt.Errorf("krew bootstrap: %w", err)
	}
	archive, err := fetch.Download(ctx, hc, url, tmp, nil)
	if err != nil {
		return fmt.Errorf("krew bootstrap: %w", err)
	}
	if err := fetch.Verify(archive, want); err != nil {
		return fmt.Errorf("krew bootstrap: %s: %w", asset, err)
	}
	dest := filepath.Join(tmp, bin)
	if err := fetch.Extract(archive, "tar.gz", "./"+bin, dest); err != nil {
		return fmt.Errorf("krew bootstrap: %w", err)
	}
	_, _, err = r.Run(ctx, []string{"KREW_ROOT=" + p.KrewRoot}, dest, "install", "krew")
	if err != nil {
		return fmt.Errorf("krew bootstrap: %w", err)
	}
	return nil
}

// List returns installed plugins, name to version. When stdout is not a
// terminal (always, for us) krew prints names only, so versions are read
// from the install receipts, a plugin without a receipt maps to ""
// and an unreadable or malformed receipt is an error. A two-column table (PLUGIN VERSION) is also accepted.
func (k Krew) List(ctx context.Context) (map[string]string, error) {
	out, err := k.run(ctx, "list")
	if err != nil {
		return nil, fmt.Errorf("kubectl krew list: %w", err)
	}
	res := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) == 0 || (len(f) == 2 && f[0] == "PLUGIN") {
			continue
		}
		if len(f) >= 2 {
			res[f[0]] = f[1]
			continue
		}
		v, err := k.receiptVersion(f[0])
		if err != nil {
			return nil, fmt.Errorf("kubectl krew list: plugin %s: %w", f[0], err)
		}
		res[f[0]] = v
	}
	return res, nil
}

// receiptVersion reads the plugin's version from its install receipt. A
// missing receipt is "" (krew can list plugins without one); an unreadable
// or malformed receipt is an error.
func (k Krew) receiptVersion(name string) (string, error) {
	if i := strings.LastIndex(name, "/"); i >= 0 { // "index/plugin" for non-default indexes
		name = name[i+1:]
	}
	b, err := os.ReadFile(filepath.Join(k.Root, "receipts", name+".yaml"))
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read receipt: %w", err)
	}
	var r struct {
		Spec struct {
			Version string `yaml:"version"`
		} `yaml:"spec"`
	}
	if err := yaml.Unmarshal(b, &r); err != nil {
		return "", fmt.Errorf("parse receipt: %w", err)
	}
	return r.Spec.Version, nil
}

// IndexEntry is one plugin in the krew index.
type IndexEntry struct {
	Name, Description string
	Installed         bool
}

// Index lists the plugins in the krew index (`kubectl krew search`). The
// output is a padded table, so columns are cut at the header's offsets.
func (k Krew) Index(ctx context.Context) ([]IndexEntry, error) {
	out, err := k.run(ctx, "search")
	if err != nil {
		return nil, fmt.Errorf("kubectl krew search: %w", err)
	}
	var res []IndexEntry
	descAt, instAt := -1, -1
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimRight(line, "\r ")
		if line == "" {
			continue
		}
		if descAt < 0 {
			if !strings.HasPrefix(line, "NAME") {
				return nil, fmt.Errorf("kubectl krew search: unexpected output %q", line)
			}
			descAt, instAt = strings.Index(line, "DESCRIPTION"), strings.Index(line, "INSTALLED")
			if descAt < 0 || instAt < descAt {
				return nil, fmt.Errorf("kubectl krew search: unexpected header %q", line)
			}
			continue
		}
		rs := []rune(line)
		if len(rs) <= instAt {
			continue
		}
		res = append(res, IndexEntry{
			Name:        strings.TrimSpace(string(rs[:descAt])),
			Description: strings.TrimSpace(string(rs[descAt:instAt])),
			Installed:   strings.HasPrefix(strings.TrimSpace(string(rs[instAt:])), "yes"),
		})
	}
	return res, nil
}

// UpdateIndex refreshes the plugin index.
func (k Krew) UpdateIndex(ctx context.Context) error { return k.do(ctx, "update") }

// Install installs one plugin.
func (k Krew) Install(ctx context.Context, name string) error { return k.do(ctx, "install", name) }

// UpgradeAll upgrades every installed plugin.
func (k Krew) UpgradeAll(ctx context.Context) error { return k.do(ctx, "upgrade") }

// Uninstall removes one plugin.
func (k Krew) Uninstall(ctx context.Context, name string) error { return k.do(ctx, "uninstall", name) }

func (k Krew) do(ctx context.Context, args ...string) error {
	if _, err := k.run(ctx, args...); err != nil {
		return fmt.Errorf("kubectl krew %s: %w", args[0], err)
	}
	return nil
}
