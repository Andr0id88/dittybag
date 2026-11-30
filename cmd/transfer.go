package cmd

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"

	"github.com/spf13/cobra"
	"go.yaml.in/yaml/v3"

	"github.com/Andr0id88/kgear/internal/apply"
	"github.com/Andr0id88/kgear/internal/catalog"
	"github.com/Andr0id88/kgear/internal/config"
	"github.com/Andr0id88/kgear/internal/paths"
)

func newExportCmd(getenv func(string) string) *cobra.Command {
	return &cobra.Command{
		Use: "export", Short: "Export your saved setup as portable YAML",
		Long:    "Write the saved CLI policies, krew plugins and Helm repositories and plugins to stdout. Machine-specific binDir is omitted. No tools are installed or queried; redirect the output to a setup file.",
		Example: "  kgear export > setup.yaml", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			p, err := paths.Resolve(getenv)
			if err != nil {
				return err
			}
			cfg, err := readSetup(p.ConfigFile())
			if err != nil {
				return err
			}
			cfg.BinDir = ""
			data, err := yaml.Marshal(cfg)
			if err != nil {
				return err
			}
			_, err = cmd.OutOrStdout().Write(data)
			return err
		},
	}
}

func newImportCmd(getenv func(string) string) *cobra.Command {
	var yes, dryRun bool
	c := &cobra.Command{
		Use: "import <setup.yaml>", Short: "Review and merge a setup file into your saved selection",
		Long:    "Review and merge a local setup file. Imported policies and URLs replace matching entries; other tools and the local binDir are kept. No tools are installed or removed. Run kgear to review installation, or kgear sync to apply the saved setup.",
		Example: "  kgear import setup.yaml\n  kgear import setup.yaml --dry-run\n  kgear import setup.yaml --yes && kgear sync", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := paths.Resolve(getenv)
			if err != nil {
				return err
			}
			imported, err := readSetup(args[0])
			if err != nil {
				return err
			}
			return importSetup(p, imported, yes, dryRun, stdinIsTTY(), cmd.InOrStdin(), cmd.OutOrStdout())
		},
	}
	c.Flags().BoolVarP(&yes, "yes", "y", false, "save the merged setup without prompting (installs nothing)")
	c.Flags().BoolVar(&dryRun, "dry-run", false, "preview the merged setup without saving")
	return c
}

// readSetup validates portable data using the same catalog as normal config.
// A plugin adopted without its source URL cannot be restored elsewhere.
func readSetup(path string) (*config.Config, error) {
	cfg, err := config.Load(path)
	if err != nil {
		return nil, err
	}
	cat, err := catalog.Load()
	if err != nil {
		return nil, err
	}
	if err := cfg.Validate(func(n string) bool { _, ok := cat.Get(n); return ok }); err != nil {
		return nil, err
	}
	for _, name := range slices.Sorted(func(yield func(string) bool) {
		for n := range cfg.Helm.Plugins {
			if !yield(n) {
				return
			}
		}
	}) {
		if cfg.Helm.Plugins[name] == "" {
			return nil, fmt.Errorf("helm.plugins.%s has no source URL; add its URL to config.yaml before transferring the setup", name)
		}
	}
	return cfg, nil
}

func localSetup(path string) (*config.Config, error) {
	cfg, err := config.Load(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	cat, err := catalog.Load()
	if err != nil {
		return nil, err
	}
	if err := cfg.Validate(func(n string) bool { _, ok := cat.Get(n); return ok }); err != nil {
		return nil, err
	}
	return cfg, nil
}

func importSetup(p paths.Paths, incoming *config.Config, yes, dryRun, terminal bool, in io.Reader, out io.Writer) error {
	baseline, err := localSetup(p.ConfigFile())
	if err != nil {
		return err
	}
	merged := mergeSetup(baseline, incoming)
	data, err := yaml.Marshal(merged)
	if err != nil {
		return err
	}
	fmt.Fprintln(out, "Merged setup (existing tools are kept; matching policies and URLs use the imported values):")
	if _, err := out.Write(data); err != nil {
		return err
	}
	if dryRun {
		_, err = fmt.Fprintln(out, "Dry run: nothing saved or installed.")
		return err
	}
	if !yes {
		if !terminal {
			return errors.New("import needs confirmation; use --dry-run to review or --yes to save without a prompt")
		}
		if !confirm(in, out, "Save this selection? No tools will be installed. [y/N] ") {
			_, err = fmt.Fprintln(out, "Nothing changed.")
			return err
		}
	}
	// Never overwrite a selection another command saved during the review.
	unlock, err := apply.Lock(p)
	if err != nil {
		return err
	}
	defer unlock()
	current, err := localSetup(p.ConfigFile())
	if err != nil {
		return err
	}
	if !config.Equal(current, baseline) {
		return errors.New("config changed during import review; run import again to review the new merge")
	}
	if err := config.Save(p.ConfigFile(), merged); err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, "Selection saved. Run kgear and press s to review installation, or kgear sync to apply it without prompts.")
	return err
}

func mergeSetup(local, incoming *config.Config) *config.Config {
	merged := &config.Config{Version: 1, CLIs: map[string]config.Policy{}, Helm: config.HelmConfig{Repos: map[string]string{}, Plugins: map[string]string{}}}
	for _, cfg := range []*config.Config{local, incoming} {
		if cfg == nil {
			continue
		}
		for n, pol := range cfg.CLIs {
			merged.CLIs[n] = pol
		}
		merged.Krew.Enabled = merged.Krew.Enabled || cfg.Krew.Enabled
		merged.Krew.Plugins = append(merged.Krew.Plugins, cfg.Krew.Plugins...)
		for n, url := range cfg.Helm.Repos {
			merged.Helm.Repos[n] = url
		}
		for n, url := range cfg.Helm.Plugins {
			merged.Helm.Plugins[n] = url
		}
		if cfg.MinAge != 0 {
			merged.MinAge = cfg.MinAge
		}
	}
	if local != nil {
		merged.BinDir = local.BinDir
	}
	slices.Sort(merged.Krew.Plugins)
	merged.Krew.Plugins = slices.Compact(merged.Krew.Plugins)
	need := func(n string) {
		if _, ok := merged.CLIs[n]; !ok {
			merged.CLIs[n] = config.Policy{Kind: config.TrackLatest}
		}
	}
	if merged.Krew.Enabled || len(merged.Krew.Plugins) > 0 {
		need("kubectl")
	}
	if len(merged.Helm.Repos)+len(merged.Helm.Plugins) > 0 {
		need("helm")
	}
	return merged
}
