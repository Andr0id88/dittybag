package plan

import (
	"errors"
	"strings"
	"testing"

	"github.com/Andr0id88/dittybag/internal/config"
	"github.com/Andr0id88/dittybag/internal/version"
)

func v(s string) version.V {
	x, err := version.Parse(s)
	if err != nil {
		panic(err)
	}
	return x
}

func vp(s string) *version.V { x := v(s); return &x }

func vs(ss ...string) []version.V {
	var out []version.V
	for _, s := range ss {
		out = append(out, v(s))
	}
	return out
}

func lines(p Plan) []string {
	var out []string
	for _, a := range p.Actions {
		out = append(out, a.String())
	}
	return out
}

func errs(p Plan) string {
	var out []string
	for _, e := range p.Errors {
		out = append(out, e.Error())
	}
	return strings.Join(out, "\n")
}

func eq(t *testing.T, got []string, want ...string) {
	t.Helper()
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}

func cfgWith(clis map[string]config.Policy) *config.Config {
	return &config.Config{Version: 1, CLIs: clis}
}

var latest = config.Policy{Kind: config.TrackLatest}

func TestSyncPinnedNeverMoves(t *testing.T) {
	cfg := cfgWith(map[string]config.Policy{"talosctl": {Kind: config.Pin, Pin: v("1.11.3")}})
	st := State{CLIs: map[string]CLIState{"talosctl": {
		Installed: vs("1.11.3"), Active: vp("1.11.3"), Available: vs("1.12.0", "1.11.3"),
	}}}
	p := Build(cfg, st, Sync, Removals{})
	if len(p.Actions) != 0 || len(p.Errors) != 0 || len(p.Notices) != 0 {
		t.Fatalf("%+v", p)
	}
}

func TestPinInstallsWhenMissing(t *testing.T) {
	cfg := cfgWith(map[string]config.Policy{"talosctl": {Kind: config.Pin, Pin: v("1.11.3")}})
	st := State{CLIs: map[string]CLIState{"talosctl": {Available: vs("1.12.0")}}}
	eq(t, lines(Build(cfg, st, Sync, Removals{})), "installed talosctl 1.11.3", "activated talosctl 1.11.3")
}

func TestSyncLatestUpgradesWithinMajor(t *testing.T) {
	cfg := cfgWith(map[string]config.Policy{"k9s": latest})
	st := State{CLIs: map[string]CLIState{"k9s": {
		Installed: vs("0.50.6"), Active: vp("0.50.6"), Available: vs("0.50.7", "0.50.6", "0.51.0-rc.1"),
	}}}
	eq(t, lines(Build(cfg, st, Sync, Removals{})), "installed k9s 0.50.7", "switched k9s 0.50.6 -> 0.50.7")
}

func TestInstalledNotActiveOnlySwitches(t *testing.T) {
	cfg := cfgWith(map[string]config.Policy{"k9s": latest})
	st := State{CLIs: map[string]CLIState{"k9s": {Installed: vs("0.50.7"), Available: vs("0.50.7")}}}
	eq(t, lines(Build(cfg, st, Sync, Removals{})), "activated k9s 0.50.7")
}

func TestSyncMajorIsNoticeOnly(t *testing.T) {
	cfg := cfgWith(map[string]config.Policy{"helm": latest})
	st := State{CLIs: map[string]CLIState{"helm": {
		Installed: vs("3.19.0"), Active: vp("3.19.0"), Available: vs("4.0.0", "3.19.0"),
	}}, HaveHelm: true}
	p := Build(cfg, st, Sync, Removals{})
	if len(p.Actions) != 0 {
		t.Fatalf("%v", lines(p))
	}
	eq(t, p.Notices, "helm 4.0.0 available (major update, pick it in the TUI)")
}

func TestNoMatchIsError(t *testing.T) {
	cfg := cfgWith(map[string]config.Policy{"talosctl": {Kind: config.TrackMinor, Major: 1, Minor: 9}})
	st := State{CLIs: map[string]CLIState{"talosctl": {Available: vs("1.11.3")}}}
	p := Build(cfg, st, Sync, Removals{})
	if len(p.Actions) != 0 || errs(p) != "talosctl: no release matches 1.9.x" {
		t.Fatalf("%v / %q", lines(p), errs(p))
	}
}

func TestSyncNeverRemoves(t *testing.T) {
	cfg := &config.Config{Version: 1, Krew: config.KrewConfig{Plugins: []string{"ctx"}}}
	st := State{HaveKubectl: true, KrewPresent: true, KrewPlugins: map[string]string{"ctx": "1", "old": "1"}}
	p := Build(cfg, st, Sync, Removals{})
	for _, a := range p.Actions {
		if a.Kind == KrewUninstall {
			t.Fatal("uninstall in sync")
		}
	}
	st.CLIs = map[string]CLIState{"stern": {Installed: vs("1.0.0"), Active: vp("1.0.0")}}
	st.HaveHelm = true
	st.HelmRepos = map[string]string{"r": "u"}
	st.HelmPlugins = map[string]string{"pl": "u"}
	p = Build(cfg, st, Sync, Removals{CLIs: []string{"stern"}, KrewPlugins: []string{"old"}, HelmRepos: []string{"r"}, HelmPlugins: []string{"pl"}})
	if !strings.Contains(errs(p), "sync never removes") {
		t.Fatalf("%q", errs(p))
	}
	for _, a := range p.Actions {
		switch a.Kind {
		case RemoveCLI, DeactivateCLI, KrewUninstall, HelmRepoRemove, HelmPluginUninstall:
			t.Fatalf("removal action in sync: %v", a)
		}
	}
}

func TestSyncRoutineRefreshes(t *testing.T) {
	cfg := &config.Config{Version: 1,
		Krew: config.KrewConfig{Plugins: []string{"ctx", "ns"}},
		Helm: config.HelmConfig{
			Repos:   map[string]string{"jetstack": "https://j"},
			Plugins: map[string]string{"diff": "https://d", "adopted": ""},
		}}
	st := State{HaveKubectl: true, HaveHelm: true, KrewPresent: true,
		KrewPlugins: map[string]string{"ctx": "1"},
		HelmRepos:   map[string]string{}, HelmPlugins: map[string]string{"adopted": "1"}}
	eq(t, lines(Build(cfg, st, Sync, Removals{})),
		"updated krew index", "installed krew plugin ns", "upgraded krew plugins",
		"added helm repo jetstack", "updated helm repos", "updated helm plugin adopted", "installed helm plugin diff")
	// Apply has no routine refreshes.
	eq(t, lines(Build(cfg, st, Apply, Removals{})),
		"installed krew plugin ns", "added helm repo jetstack", "installed helm plugin diff")
}

func TestHelmAdoptedPluginNeverInstalled(t *testing.T) {
	cfg := &config.Config{Version: 1, Helm: config.HelmConfig{Plugins: map[string]string{"adopted": ""}}}
	st := State{HaveHelm: true, HelmRepos: map[string]string{}, HelmPlugins: map[string]string{}}
	if got := lines(Build(cfg, st, Sync, Removals{})); len(got) != 0 {
		t.Fatalf("%v", got)
	}
}

func TestApplyRemovesOnlyListed(t *testing.T) {
	cfg := &config.Config{Version: 1, CLIs: map[string]config.Policy{"k9s": latest}}
	st := State{
		CLIs: map[string]CLIState{
			"k9s":     {Installed: vs("0.50.7"), Active: vp("0.50.7"), Available: vs("0.50.7")},
			"kubectx": {Installed: vs("0.9.5", "0.9.4"), Active: vp("0.9.5")},
			"stern":   {Installed: vs("1.0.0"), Active: vp("1.0.0")},
		},
		HaveKubectl: true, KrewPresent: true, KrewPlugins: map[string]string{"a": "1", "b": "1"},
		HaveHelm: true, HelmRepos: map[string]string{"r1": "u", "r2": "u"}, HelmPlugins: map[string]string{"p1": "u", "p2": "u"},
	}
	rm := Removals{CLIs: []string{"kubectx"}, KrewPlugins: []string{"a"}, HelmRepos: []string{"r1"}, HelmPlugins: []string{"p1"}}
	eq(t, lines(Build(cfg, st, Apply, rm)),
		"uninstalled krew plugin a", "removed helm repo r1", "uninstalled helm plugin p1",
		"removed kubectx 0.9.4", "deactivated kubectx", "removed kubectx 0.9.5")
	// Nothing listed, nothing removed even though stern and plugin b are around.
	if got := lines(Build(cfg, st, Apply, Removals{})); len(got) != 0 {
		t.Fatalf("%v", got)
	}
}

func TestSourceErrorBecomesPlanError(t *testing.T) {
	cfg := cfgWith(map[string]config.Policy{"kubectl": latest, "k9s": latest})
	st := State{HaveKubectl: true, CLIs: map[string]CLIState{
		"kubectl": {Err: errors.New("github rate limited, set GITHUB_TOKEN")},
		"k9s":     {Available: vs("0.50.7")},
	}}
	p := Build(cfg, st, Sync, Removals{})
	if errs(p) != "kubectl: github rate limited, set GITHUB_TOKEN" {
		t.Fatalf("%q", errs(p))
	}
	eq(t, lines(p), "installed k9s 0.50.7", "activated k9s 0.50.7")
}

func TestSyncConflictIsError(t *testing.T) {
	cfg := cfgWith(map[string]config.Policy{"kubectl": latest})
	st := State{HaveKubectl: true, CLIs: map[string]CLIState{"kubectl": {
		Available: vs("1.34.2"), Conflicts: []string{"~/.local/bin/kubectl"},
	}}}
	p := Build(cfg, st, Sync, Removals{})
	if len(p.Actions) != 0 || errs(p) != "kubectl: ~/.local/bin/kubectl is not managed by dittybag; open dittybag to take it over" {
		t.Fatalf("%v / %q", lines(p), errs(p))
	}
}

func TestApplyConflictMovesAside(t *testing.T) {
	cfg := cfgWith(map[string]config.Policy{"kubectl": latest})
	st := State{HaveKubectl: true, CLIs: map[string]CLIState{"kubectl": {
		Available: vs("1.34.2"), Conflicts: []string{"/b/kubectl"},
	}}}
	eq(t, lines(Build(cfg, st, Apply, Removals{})),
		"moved aside /b/kubectl -> /b/kubectl.pre-dittybag", "installed kubectl 1.34.2", "activated kubectl 1.34.2")
}

func TestKrewBootstrapOrderedAfterKubectl(t *testing.T) {
	cfg := &config.Config{Version: 1,
		CLIs: map[string]config.Policy{"k9s": latest, "kubectl": latest},
		Krew: config.KrewConfig{Plugins: []string{"ctx"}}}
	st := State{HaveKubectl: true, CLIs: map[string]CLIState{
		"k9s": {Available: vs("0.50.7")}, "kubectl": {Available: vs("1.34.2")},
	}}
	eq(t, lines(Build(cfg, st, Sync, Removals{})),
		"installed kubectl 1.34.2", "activated kubectl 1.34.2",
		"installed k9s 0.50.7", "activated k9s 0.50.7",
		"installed krew", "installed krew plugin ctx")
}

func TestKrewNeedsKubectl(t *testing.T) {
	cfg := &config.Config{Version: 1, Krew: config.KrewConfig{Plugins: []string{"ctx"}}}
	p := Build(cfg, State{}, Sync, Removals{})
	if len(p.Actions) != 0 || errs(p) != "krew needs kubectl" {
		t.Fatalf("%v / %q", lines(p), errs(p))
	}
}

func TestHelmNeedsHelm(t *testing.T) {
	cfg := &config.Config{Version: 1, Helm: config.HelmConfig{Repos: map[string]string{"r": "u"}}}
	p := Build(cfg, State{}, Sync, Removals{})
	if len(p.Actions) != 0 || errs(p) != "helm repos need helm; add helm in the CLIs tab" {
		t.Fatalf("%v / %q", lines(p), errs(p))
	}
}

func TestHelmRepoURLChangeReAdds(t *testing.T) {
	cfg := &config.Config{Version: 1, Helm: config.HelmConfig{Repos: map[string]string{"a": "https://new", "b": "https://b"}}}
	st := State{HaveHelm: true, HelmRepos: map[string]string{"a": "https://old", "b": "https://b"}, HelmPlugins: map[string]string{}}
	p := Build(cfg, st, Apply, Removals{})
	eq(t, lines(p), "added helm repo a")
	if p.Actions[0].Detail != "https://new" {
		t.Fatalf("%+v", p.Actions[0])
	}
}

func TestSectionErrorsSkipSection(t *testing.T) {
	cfg := &config.Config{Version: 1,
		Krew: config.KrewConfig{Plugins: []string{"ctx"}},
		Helm: config.HelmConfig{Repos: map[string]string{"r": "u"}}}
	st := State{HaveKubectl: true, HaveHelm: true, KrewPresent: true,
		KrewErr: errors.New("list failed"), HelmErr: errors.New("repo list failed")}
	p := Build(cfg, st, Sync, Removals{})
	if len(p.Actions) != 0 {
		t.Fatalf("%v", lines(p))
	}
	if errs(p) != "krew: list failed\nhelm: repo list failed" {
		t.Fatalf("%q", errs(p))
	}
}

func TestActionStrings(t *testing.T) {
	cases := []struct {
		a    Action
		want string
	}{
		{Action{Kind: InstallCLI, Name: "talosctl", To: "1.11.3"}, "installed talosctl 1.11.3"},
		{Action{Kind: SwitchCLI, Name: "k9s", From: "0.50.6", To: "0.50.7"}, "switched k9s 0.50.6 -> 0.50.7"},
		{Action{Kind: SwitchCLI, Name: "k9s", To: "0.50.7"}, "activated k9s 0.50.7"},
		{Action{Kind: RemoveCLI, Name: "k9s", To: "0.50.7"}, "removed k9s 0.50.7"},
		{Action{Kind: MoveAside, Name: "kubectl", From: "/b/kubectl", To: "/b/kubectl.pre-dittybag"}, "moved aside /b/kubectl -> /b/kubectl.pre-dittybag"},
		{Action{Kind: BootstrapKrew}, "installed krew"},
		{Action{Kind: KrewUpdateIndex}, "updated krew index"},
		{Action{Kind: KrewInstall, Name: "ctx"}, "installed krew plugin ctx"},
		{Action{Kind: KrewUpgradeAll}, "upgraded krew plugins"},
		{Action{Kind: KrewUpgradeAll, Name: "ctx", From: "0.9.4", To: "0.9.5"}, "upgraded krew plugin ctx 0.9.4 -> 0.9.5"},
		{Action{Kind: KrewUninstall, Name: "ctx"}, "uninstalled krew plugin ctx"},
		{Action{Kind: HelmRepoAdd, Name: "jetstack"}, "added helm repo jetstack"},
		{Action{Kind: HelmRepoRemove, Name: "jetstack"}, "removed helm repo jetstack"},
		{Action{Kind: HelmRepoUpdate}, "updated helm repos"},
		{Action{Kind: HelmPluginInstall, Name: "diff"}, "installed helm plugin diff"},
		{Action{Kind: HelmPluginUpdate, Name: "diff"}, "updated helm plugin diff"},
		{Action{Kind: HelmPluginUninstall, Name: "diff"}, "uninstalled helm plugin diff"},
	}
	for _, c := range cases {
		if got := c.a.String(); got != c.want {
			t.Errorf("got %q want %q", got, c.want)
		}
	}
}

func TestApplyRemoveReadErrorIsReported(t *testing.T) {
	cfg := cfgWith(nil)
	st := State{CLIs: map[string]CLIState{"stern": {Err: errors.New("read tools dir failed")}}}
	p := Build(cfg, st, Apply, Removals{CLIs: []string{"stern"}})
	if len(p.Actions) != 0 || errs(p) != "stern: read tools dir failed" {
		t.Fatalf("%v / %q", lines(p), errs(p))
	}
}

// An adopted helm plugin has no URL; once it is gone it cannot be reinstalled.
func TestHelmPluginWithoutURLMissingIsNotice(t *testing.T) {
	cfg := &config.Config{Version: 1, Helm: config.HelmConfig{Plugins: map[string]string{"diff": "", "kept": ""}}}
	st := State{HaveHelm: true, HelmPlugins: map[string]string{"kept": "1.0.0"}, CLIs: map[string]CLIState{}}
	want := "helm plugin diff has no source URL; reinstall it once with its URL to manage it"
	for _, mode := range []Mode{Apply, Sync} {
		p := Build(cfg, st, mode, Removals{})
		if len(p.Notices) != 1 || p.Notices[0] != want {
			t.Errorf("mode %v: notices %q", mode, p.Notices)
		}
		for _, a := range p.Actions {
			if a.Name == "diff" {
				t.Errorf("mode %v: action %v", mode, a)
			}
		}
	}
}

func TestApplyVersionedConflictMovesAside(t *testing.T) {
	cfg := cfgWith(map[string]config.Policy{"talosctl": latest})
	st := State{CLIs: map[string]CLIState{"talosctl": {
		Available:          vs("1.11.3"),
		VersionedConflicts: map[string][]string{"1-11-3": {"/b/talosctl-1-11-3"}, "1-10-0": {"/b/talosctl-1-10-0"}},
	}}}
	eq(t, lines(Build(cfg, st, Apply, Removals{})),
		"moved aside /b/talosctl-1-11-3 -> /b/talosctl-1-11-3.pre-dittybag", "installed talosctl 1.11.3", "activated talosctl 1.11.3")
}

func TestSyncVersionedConflictIsError(t *testing.T) {
	cfg := cfgWith(map[string]config.Policy{"talosctl": latest})
	st := State{CLIs: map[string]CLIState{"talosctl": {
		Available:          vs("1.11.3"),
		VersionedConflicts: map[string][]string{"1-11-3": {"/b/talosctl-1-11-3"}},
	}}}
	p := Build(cfg, st, Sync, Removals{})
	if len(p.Actions) != 0 || errs(p) != "talosctl: /b/talosctl-1-11-3 is not managed by dittybag; open dittybag to take it over" {
		t.Fatalf("%v / %q", lines(p), errs(p))
	}
}

func TestVersionedConflictIgnoredWhenNotInstalling(t *testing.T) {
	cfg := cfgWith(map[string]config.Policy{"talosctl": latest})
	st := State{CLIs: map[string]CLIState{"talosctl": {
		Available: vs("1.11.3"), Installed: vs("1.11.3"),
		VersionedConflicts: map[string][]string{"1-11-3": {"/b/talosctl-1-11-3"}, "1-10-0": {"/b/talosctl-1-10-0"}},
	}}}
	eq(t, lines(Build(cfg, st, Sync, Removals{})), "activated talosctl 1.11.3")
}

// A first install under track latest stays in the system copy's major, as
// the TUI's "will install" status promises.
func TestBuildLatestStaysInSystemMajor(t *testing.T) {
	sv := v("3.19.0")
	cfg := &config.Config{Version: 1, CLIs: map[string]config.Policy{"helm": {Kind: config.TrackLatest}}}
	st := State{CLIs: map[string]CLIState{"helm": {
		Available: vs("4.0.1", "3.19.2", "3.19.0"),
		System:    &SystemCopy{Path: "/usr/local/bin/helm", Version: &sv},
	}}}
	p := Build(cfg, st, Apply, Removals{})
	if len(p.Errors) != 0 || len(p.Actions) != 2 || p.Actions[0].Kind != InstallCLI || p.Actions[0].To != "3.19.2" {
		t.Fatalf("%+v", p)
	}
	if len(p.Notices) != 1 || !strings.Contains(p.Notices[0], "4.0.1") {
		t.Fatalf("notices %v", p.Notices)
	}
}
