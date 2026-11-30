package plan

import (
	"slices"
	"testing"
	"time"

	"github.com/Andr0id88/kgear/internal/config"
	"github.com/Andr0id88/kgear/internal/version"
)

var clock = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

func ago(days float64) time.Time { return clock.Add(-time.Duration(days * 24 * float64(time.Hour))) }

func minAgeCfg(clis map[string]config.Policy) *config.Config {
	return &config.Config{Version: 1, MinAge: config.Age(72 * time.Hour), CLIs: clis,
		Krew: config.KrewConfig{Plugins: []string{"neat"}}}
}

func TestHoldYoungKeepsSyncBehind(t *testing.T) {
	act := v("1.36.5")
	cfg := minAgeCfg(map[string]config.Policy{
		"kubectl": {Kind: config.TrackLatest},
		"k9s":     {Kind: config.TrackLatest},
		"helm":    {Kind: config.Pin, Pin: v("3.19.0")},
		"stern":   {Kind: config.TrackLatest},
	})
	st := State{HaveKubectl: true, KrewPresent: true, KrewPlugins: map[string]string{"neat": "v1"}, CLIs: map[string]CLIState{
		// 1.36.7 is a day old, 1.36.6 four days: sync moves to 1.36.6.
		"kubectl": {Installed: []version.V{act}, Active: &act, Available: vs("1.36.7", "1.36.6", "1.36.5"),
			Released: map[version.V]time.Time{v("1.36.7"): ago(1), v("1.36.6"): ago(4), v("1.36.5"): ago(30)}},
		// Not installed and every release young: nothing installed.
		"k9s": {Available: vs("0.50.7"), Released: map[version.V]time.Time{v("0.50.7"): ago(0.5)}},
		// A pin never moves, whatever the dates.
		"helm": {Installed: vs("3.19.0"), Active: ptr(v("3.19.0")), Available: vs("3.19.1", "3.19.0"),
			Released: map[version.V]time.Time{v("3.19.1"): ago(1)}},
		// No date known: old enough.
		"stern": {Available: vs("1.30.0")},
	}}
	held, notices := HoldYoung(cfg, st, clock)
	p := Build(cfg, held, Sync, Removals{})
	got := map[string]string{}
	for _, a := range p.Actions {
		if a.Kind == InstallCLI || a.Kind == SwitchCLI {
			got[a.Name] = a.To
		}
	}
	if got["kubectl"] != "1.36.6" || got["stern"] != "1.30.0" || got["k9s"] != "" || got["helm"] != "" || len(p.Errors) != 0 {
		t.Fatalf("actions %v errors %v", p.Actions, p.Errors)
	}
	if !slices.ContainsFunc(p.Actions, func(a Action) bool { return a.Kind == KrewUpgradeAll }) {
		t.Fatalf("krew untouched by minAge: %v", p.Actions)
	}
	wantN := []string{
		"k9s 0.50.7 held back by minAge: 3 more days",
		"kubectl 1.36.7 held back by minAge: 2 more days",
	}
	if !slices.Equal(notices, wantN) {
		t.Fatalf("notices %q", notices)
	}
	// Off: the state is untouched.
	cfg.MinAge = 0
	if same, n := HoldYoung(cfg, st, clock); len(n) != 0 || len(same.CLIs["kubectl"].Available) != 3 {
		t.Fatalf("off changed the state: %v %v", n, same.CLIs["kubectl"])
	}
}

func TestHeldBackKey(t *testing.T) {
	a, b := "kubectl 1.36.7 held back by minAge: 2 more days", "kubectl 1.36.7 held back by minAge: 1 more day"
	if NoticeKey(a) != NoticeKey(b) || NoticeKey(a) == NoticeKey("kubectl 1.36.8 held back by minAge: 3 more days") {
		t.Fatal("held-back notices of one release must share a key")
	}
	if NoticeKey("other") != "other" {
		t.Fatal("other notices are their own key")
	}
}

func TestWaitLeft(t *testing.T) {
	cs := CLIState{Released: map[version.V]time.Time{v("1.0.0"): ago(1), v("0.9.0"): ago(5)}}
	if left, young := WaitLeft(cs, v("1.0.0"), config.Age(72*time.Hour), clock); !young || left != 48*time.Hour {
		t.Fatalf("%v %v", left, young)
	}
	if _, young := WaitLeft(cs, v("0.9.0"), config.Age(72*time.Hour), clock); young {
		t.Fatal("old release held")
	}
	if _, young := WaitLeft(cs, v("2.0.0"), config.Age(72*time.Hour), clock); young {
		t.Fatal("undated release held")
	}
	for d, want := range map[time.Duration]string{48 * time.Hour: "2 days", 30 * time.Hour: "2 days", 5 * time.Hour: "1 day", 24 * time.Hour: "1 day"} {
		if got := DaysLeft(d); got != want {
			t.Errorf("%v: %q want %q", d, got, want)
		}
	}
}
func ptr(x version.V) *version.V { return &x }

// A young release already active (picked by hand) is never undone.
func TestHoldYoungNeverMovesBack(t *testing.T) {
	act := v("1.36.7")
	cfg := minAgeCfg(map[string]config.Policy{"kubectl": {Kind: config.TrackLatest}})
	cfg.Krew.Plugins = nil
	st := State{HaveKubectl: true, CLIs: map[string]CLIState{
		"kubectl": {Installed: vs("1.36.7", "1.36.6"), Active: &act, Available: vs("1.36.7", "1.36.6"),
			Released: map[version.V]time.Time{v("1.36.7"): ago(1), v("1.36.6"): ago(9)}},
	}}
	held, notices := HoldYoung(cfg, st, clock)
	if p := Build(cfg, held, Sync, Removals{}); len(p.Actions) != 0 || len(p.Errors) != 0 || len(notices) != 0 {
		t.Fatalf("actions %v errors %v notices %v", p.Actions, p.Errors, notices)
	}
}
