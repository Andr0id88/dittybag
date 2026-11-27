package cmd

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"sync"
	"syscall"

	tea "charm.land/bubbletea/v2"
	"github.com/spf13/cobra"

	"github.com/Andr0id88/dittybag/internal/adopt"
	"github.com/Andr0id88/dittybag/internal/apply"
	"github.com/Andr0id88/dittybag/internal/config"
	"github.com/Andr0id88/dittybag/internal/helm"
	"github.com/Andr0id88/dittybag/internal/krew"
	"github.com/Andr0id88/dittybag/internal/plan"
	"github.com/Andr0id88/dittybag/internal/tui"
	"github.com/Andr0id88/dittybag/internal/version"
)

// isTerminal reports whether stdout is a terminal; tests replace it.
var isTerminal = stdoutIsTTY

// runTUI is `dittybag` without a subcommand.
func runTUI(cmd *cobra.Command) error {
	stderr := cmd.ErrOrStderr()
	if !isTerminal() {
		fmt.Fprintln(stderr, "dittybag: the interactive screen needs a terminal.")
		fmt.Fprintln(stderr, "Run `dittybag sync` to update the configured tools without one, or `dittybag --help` for all commands.")
		return exitError{exitConfig}
	}
	ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	d, err := loadDeps(ctx, os.Getenv)
	if err != nil {
		fmt.Fprintln(stderr, "dittybag:", err)
		return exitError{exitFailed}
	}
	var adopted []string
	firstRun := false
	if d.CfgErr != nil {
		if !errors.Is(d.CfgErr, fs.ErrNotExist) {
			fmt.Fprintln(stderr, "dittybag:", d.CfgErr)
			return exitError{exitConfig}
		}
		fmt.Fprintln(stderr, "First run: looking for tools already on this machine...")
		var cfg *config.Config
		cfg, adopted, err = adoptMachine(ctx, d)
		if err == nil {
			d, err = deps(ctx, d.Paths, cfg, os.Getenv)
		}
		if err != nil {
			fmt.Fprintln(stderr, "dittybag:", err)
			return exitError{exitFailed}
		}
		firstRun = true
	}
	if _, err := tea.NewProgram(tui.New(tuiDeps(ctx, d, firstRun, adopted)), tea.WithContext(ctx)).Run(); err != nil &&
		!errors.Is(err, tea.ErrProgramKilled) {
		fmt.Fprintln(stderr, "dittybag:", err)
		return exitError{exitFailed}
	}
	return nil
}

// adoptMachine builds the first-run config from what is installed. d holds
// only paths: there is no config yet.
func adoptMachine(ctx context.Context, d *Deps) (*config.Config, []string, error) {
	base, err := deps(ctx, d.Paths, &config.Config{Version: 1}, os.Getenv)
	if err != nil {
		return nil, nil, err
	}
	var k *krew.Krew
	if base.Krew != nil && base.Krew.Present() {
		k = base.Krew
	}
	return adopt.Adopt(ctx, base.Catalog, base.runner(), base.lookPath(), k, observableHelm(base))
}

// lookPath returns the configured LookPath or exec.LookPath.
func (d *Deps) lookPath() func(string) (string, error) {
	if d.LookPath != nil {
		return d.LookPath
	}
	return exec.LookPath
}

// observableHelm is d.Helm when its binary exists: one that is about to be
// installed cannot list repos yet.
func observableHelm(d *Deps) *helm.Helm {
	if d.Helm == nil {
		return nil
	}
	if _, err := os.Stat(d.Helm.Bin); err != nil {
		return nil
	}
	return d.Helm
}

// withConfig is d with krew and helm resolved for cfg (a newly ticked helm
// lives in the bin dir once applied).
func (d *Deps) withConfig(cfg *config.Config) *Deps {
	c := *d
	c.Cfg = cfg
	c.wireTools()
	return &c
}

// tuiDeps adapts the command's dependencies to the TUI. Apply takes the same
// lock as sync and resolves krew and helm from the last saved config.
func tuiDeps(ctx context.Context, d *Deps, firstRun bool, adopted []string) tui.Deps {
	var mu sync.Mutex
	current := d.Cfg
	cur := func() *Deps {
		mu.Lock()
		defer mu.Unlock()
		return d.withConfig(current)
	}
	return tui.Deps{
		Context: ctx,
		Config:  d.Cfg, FirstRun: firstRun, Adopted: adopted, Catalog: d.Catalog,
		Observe: func(ctx context.Context, cfg *config.Config) plan.State {
			dd := d.withConfig(cfg)
			return plan.Observe(ctx, cfg, dd.Catalog, dd.Store, dd.Source, dd.Krew, observableHelm(dd), dd.lookPath())
		},
		KrewIndex: func(ctx context.Context) ([]krew.IndexEntry, error) {
			dd := cur()
			if dd.Krew == nil || !dd.Krew.Present() {
				return nil, errors.New("krew not installed")
			}
			return dd.Krew.Index(ctx)
		},
		Apply: func(ctx context.Context, p plan.Plan, progress func(plan.Action, error)) (apply.Result, error) {
			unlock, err := apply.Lock(d.Paths)
			if err != nil {
				return apply.Result{}, err
			}
			defer unlock()
			dd := cur()
			env := apply.Env{
				Store: dd.Store, Source: dd.Source, Catalog: dd.Catalog, Krew: dd.Krew, Helm: dd.Helm,
				Bootstrap: dd.Bootstrap, Target: dd.Target,
			}
			return apply.Execute(ctx, env, p, progress), nil
		},
		SaveConfig: func(cfg *config.Config) error {
			if err := config.Save(d.Paths.ConfigFile(), cfg); err != nil {
				return err
			}
			mu.Lock()
			current = cfg
			mu.Unlock()
			return nil
		},
		LastSync: func() (*apply.Summary, error) { return apply.ReadSummary(d.Paths) },
		Versions: func(ctx context.Context, tool string) ([]version.V, error) {
			t, ok := d.Catalog.Get(tool)
			if !ok {
				return nil, fmt.Errorf("unknown tool %s", tool)
			}
			return d.Source.Versions(ctx, t)
		},
	}
}
