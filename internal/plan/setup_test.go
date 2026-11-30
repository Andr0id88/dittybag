package plan

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Andr0id88/kgear/internal/config"
)

func TestKrewSetupPlansBootstrapWithoutPlugins(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("version: 1\nclis:\n  kubectl: {pin: '1.34.2'}\nkrew:\n  enabled: true\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	p := Build(cfg, State{CLIs: map[string]CLIState{}}, Apply, Removals{})
	if len(p.Errors) != 0 {
		t.Fatal(p.Errors)
	}
	if len(p.Actions) != 3 || p.Actions[0].Kind != InstallCLI || p.Actions[1].Kind != SwitchCLI || p.Actions[2].Kind != BootstrapKrew {
		t.Fatalf("plan: %+v", p)
	}
}

func TestNewlySelectedHelmSatisfiesRepoDependency(t *testing.T) {
	cfg := &config.Config{Version: 1, CLIs: map[string]config.Policy{"helm": {Kind: config.Pin, Pin: v("3.19.0")}}, Helm: config.HelmConfig{Repos: map[string]string{"example": "https://charts.example.com"}}}
	p := Build(cfg, State{CLIs: map[string]CLIState{}}, Apply, Removals{})
	if len(p.Errors) > 0 {
		t.Fatalf("configured helm not recognized: %v", p.Errors)
	}
	if len(p.Actions) != 3 || p.Actions[0].Kind != InstallCLI || p.Actions[1].Kind != SwitchCLI || p.Actions[2].Kind != HelmRepoAdd {
		t.Fatalf("plan: %+v", p)
	}
}
