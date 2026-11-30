// Package cmd defines the kgear command line.
package cmd

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"github.com/spf13/cobra"

	"github.com/Andr0id88/kgear/internal/catalog"
	"github.com/Andr0id88/kgear/internal/config"
	"github.com/Andr0id88/kgear/internal/github"
	"github.com/Andr0id88/kgear/internal/helm"
	"github.com/Andr0id88/kgear/internal/krew"
	"github.com/Andr0id88/kgear/internal/paths"
	"github.com/Andr0id88/kgear/internal/runner"
	"github.com/Andr0id88/kgear/internal/source"
	"github.com/Andr0id88/kgear/internal/store"
)

// BuildInfo describes the running binary.
type BuildInfo struct{ Version, Commit, Date string }

// exitError carries a process exit code out of a cobra command; the message
// has already been printed.
type exitError struct{ code int }

func (e exitError) Error() string { return fmt.Sprintf("exit status %d", e.code) }

func newRootCmd(v BuildInfo) *cobra.Command {
	root := &cobra.Command{
		Use:           "kgear",
		Short:         "Manage the tools on a Kubernetes workstation",
		SilenceUsage:  true,
		SilenceErrors: true,
		Args:          cobra.NoArgs,
		RunE:          func(cmd *cobra.Command, _ []string) error { return runTUI(cmd, v) },
	}
	root.Flags().Bool("no-mouse", false, "leave the mouse to the terminal (also KGEAR_NO_MOUSE=1), so text can be selected as usual")
	root.Flags().String("theme", "", "colour theme: kgear, terminal (the terminal's 16 colours) or mono (also KGEAR_THEME; NO_COLOR forces mono; T switches)")
	root.AddCommand(newVersionCmd(v), newSyncCmd(), newDoctorCmd(), newCleanupCmd(), newCronCmd(), newTakeoverCmd(), newSelfUpdateCmd(v),
		newExportCmd(os.Getenv), newImportCmd(os.Getenv), newUseCmd(os.Getenv), newInstallCmd(os.Getenv), newRemoveCmd(os.Getenv), newListCmd(os.Getenv), newOutdatedCmd(os.Getenv))
	return root
}

// Execute runs the CLI and returns the process exit code.
func Execute(v BuildInfo) int {
	if err := newRootCmd(v).Execute(); err != nil {
		var ee exitError
		if errors.As(err, &ee) {
			return ee.code
		}
		fmt.Fprintln(os.Stderr, "error:", err)
		return 1
	}
	return 0
}

// Deps is everything a command needs, wired once. CfgErr is the outcome of
// loading and validating the config; when it is set the remaining fields
// (other than Paths) are not populated.
type Deps struct {
	Paths   paths.Paths
	Cfg     *config.Config
	CfgErr  error
	Catalog *catalog.Catalog
	Store   store.Store
	Source  source.Source
	// Krew and Helm point at the binaries sync will use, by absolute path.
	// A binary that kgear is about to install may not exist yet.
	Krew      *krew.Krew
	Helm      *helm.Helm
	Bootstrap func(ctx context.Context) error
	Target    catalog.Target
	LookPath  func(string) (string, error) // defaults to exec.LookPath
	// SysLookPath finds a tool's copy on PATH that kgear does not own;
	// it defaults to walking $PATH past paths that resolve into the store.
	SysLookPath func(string) (string, error)
	Runner      runner.Runner // defaults to runner.New()
	// Ostree overrides the rpm-ostree check of takeover; nil stats
	// /run/ostree-booted.
	Ostree *bool
	// Now is the clock minAge is judged by; nil is time.Now.
	Now func() time.Time
}

// now is the configured clock or time.Now.
func (d *Deps) now() time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}

// runner returns the configured Runner or the guarded production one.
func (d *Deps) runner() runner.Runner {
	if d.Runner != nil {
		return d.Runner
	}
	return runner.New()
}

// loadDeps resolves paths, loads and validates the config and wires deps. An
// error is an environment problem; a config problem is recorded in CfgErr.
func loadDeps(ctx context.Context, getenv func(string) string) (*Deps, error) {
	p, err := paths.Resolve(getenv)
	if err != nil {
		return nil, err
	}
	cat, err := catalog.Load()
	if err != nil {
		return nil, err
	}
	cfg, err := loadConfig(p, cat)
	if err != nil {
		return &Deps{Paths: p, CfgErr: err}, nil
	}
	return deps(ctx, p, cfg, getenv)
}

// loadConfig reads and validates the config; a missing file is an error
// wrapping fs.ErrNotExist.
func loadConfig(p paths.Paths, cat *catalog.Catalog) (*config.Config, error) {
	cfg, err := config.Load(p.ConfigFile())
	if err == nil {
		err = cfg.Validate(func(n string) bool { _, ok := cat.Get(n); return ok })
	}
	return cfg, err
}

// isFirstRun judges loadConfig's error: no config at all is a first run
// (the TUI adopts the machine and welcomes); any other error stays one.
func isFirstRun(cfgErr error) (bool, error) {
	switch {
	case cfgErr == nil:
		return false, nil
	case errors.Is(cfgErr, fs.ErrNotExist):
		return true, nil
	}
	return false, cfgErr
}

// deps wires the production dependencies. The runner is always runner.New().
func deps(ctx context.Context, p paths.Paths, cfg *config.Config, getenv func(string) string) (*Deps, error) {
	p = p.WithBin(cfg.BinDir)
	cat, err := catalog.Load()
	if err != nil {
		return nil, err
	}
	r := runner.New()
	hc := newHTTPClient()
	gh := &github.Client{
		HTTP:     hc,
		Token:    github.TokenFrom(ctx, getenv, r),
		CacheDir: p.Cache,
	}
	tg := catalog.Target{OS: runtime.GOOS, Arch: runtime.GOARCH}
	st := store.Store{P: p}
	d := &Deps{
		Paths: p, Cfg: cfg, Catalog: cat, Store: st,
		Source: source.New(gh, hc), Target: tg, LookPath: exec.LookPath,
		Bootstrap: func(ctx context.Context) error {
			return krew.Bootstrap(ctx, p, gh, hc, r, tg)
		},
	}
	d.wireTools()
	return d, nil
}

// wireTools resolves krew and helm for d.Cfg, by absolute path: cron's PATH
// has neither kubectl nor helm.
func (d *Deps) wireTools() {
	r := d.runner()
	d.Krew, d.Helm = nil, nil
	if kubectl := d.resolveBin("kubectl"); kubectl != "" {
		d.Krew = &krew.Krew{R: r, Root: d.Paths.KrewRoot, Kubectl: kubectl}
	}
	if helmBin := d.resolveBin("helm"); helmBin != "" {
		d.Helm = &helm.Helm{R: r, Bin: helmBin}
	}
}

// resolveBin finds name: the link in the bin dir when kgear owns it or is
// configured to install it, else an existing executable there (cron's PATH
// excludes the bin dir), else PATH, else "".
func (d *Deps) resolveBin(name string) string {
	managed := filepath.Join(d.Paths.Bin, name)
	if _, ok := d.Cfg.CLIs[name]; ok || d.Store.Owned(managed) {
		return managed
	}
	if fi, err := os.Stat(managed); err == nil && fi.Mode().IsRegular() && fi.Mode().Perm()&0o111 != 0 {
		return managed
	}
	look := d.LookPath
	if look == nil {
		look = exec.LookPath
	}
	if found, err := look(name); err == nil {
		if abs, err := filepath.Abs(found); err == nil {
			return abs
		}
	}
	return ""
}

// newHTTPClient builds the client for downloads and the GitHub API.
func newHTTPClient() *http.Client {
	// No overall Timeout: it would cap whole downloads. Connection setup is
	// bounded here, everything else is cancelled through ctx.
	return &http.Client{Transport: &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		TLSHandshakeTimeout:   30 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
		ForceAttemptHTTP2:     true,
	}}
}
