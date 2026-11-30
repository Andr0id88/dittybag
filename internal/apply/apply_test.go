package apply

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/Andr0id88/dittybag/internal/catalog"
	"github.com/Andr0id88/dittybag/internal/helm"
	"github.com/Andr0id88/dittybag/internal/krew"
	"github.com/Andr0id88/dittybag/internal/paths"
	"github.com/Andr0id88/dittybag/internal/plan"
	"github.com/Andr0id88/dittybag/internal/runner"
	"github.com/Andr0id88/dittybag/internal/store"
	"github.com/Andr0id88/dittybag/internal/version"
)

type fakeSource struct{ failFor map[string]bool }

func (f *fakeSource) Versions(context.Context, catalog.Tool) ([]version.V, error) { return nil, nil }

func (f *fakeSource) Fetch(_ context.Context, t catalog.Tool, _ version.V, _ catalog.Target, dest string, _ func(done, total int64)) error {
	if f.failFor[t.Name] {
		return errors.New("download failed")
	}
	for _, b := range t.Binaries {
		if err := os.WriteFile(filepath.Join(dest, b), []byte("#!/bin/sh\n"), 0o755); err != nil {
			return err
		}
	}
	return nil
}

func testPaths(t *testing.T) paths.Paths {
	d := t.TempDir()
	return paths.Paths{Home: d, Data: d + "/data", Cache: d + "/cache", State: d + "/state", Bin: d + "/bin", KrewRoot: d + "/krew"}
}

func storeFor(t *testing.T) store.Store { return store.Store{P: testPaths(t)} }

func testEnv(t *testing.T, src *fakeSource) Env {
	cat, err := catalog.Load()
	if err != nil {
		t.Fatal(err)
	}
	return Env{Store: store.Store{P: testPaths(t)}, Source: src, Catalog: cat, Target: catalog.Target{OS: "linux", Arch: "amd64"}}
}

func TestExecuteContinuesAfterFailure(t *testing.T) {
	env := testEnv(t, &fakeSource{failFor: map[string]bool{"k9s": true}})
	p := plan.Plan{Actions: []plan.Action{
		{Kind: plan.InstallCLI, Name: "k9s", To: "0.50.7"},
		{Kind: plan.InstallCLI, Name: "yq", To: "4.44.1"},
		{Kind: plan.SwitchCLI, Name: "yq", To: "4.44.1"},
	}}
	var seen int
	res := Execute(context.Background(), env, p, func(e Event) {
		if e.Kind == Finished {
			seen++
		}
	})
	if len(res.Failed) != 1 || res.Failed[0].Action.Name != "k9s" {
		t.Fatalf("failed = %+v", res.Failed)
	}
	if len(res.Done) != 2 || seen != 3 {
		t.Fatalf("done = %+v, progress calls = %d", res.Done, seen)
	}
	if _, err := os.Lstat(filepath.Join(env.Store.P.Bin, "yq")); err != nil {
		t.Errorf("yq not activated: %v", err)
	}
}

func TestExecuteSkipsSwitchAfterFailedInstall(t *testing.T) {
	env := testEnv(t, &fakeSource{failFor: map[string]bool{"k9s": true}})
	p := plan.Plan{Actions: []plan.Action{
		{Kind: plan.InstallCLI, Name: "k9s", To: "0.50.7"},
		{Kind: plan.SwitchCLI, Name: "k9s", To: "0.50.7"},
	}}
	res := Execute(context.Background(), env, p, nil)
	if len(res.Failed) != 2 || len(res.Done) != 0 {
		t.Fatalf("%+v", res)
	}
	if got := res.Failed[1].Err.Error(); got != "skipped: install failed" {
		t.Errorf("skip error = %q", got)
	}
}

func TestExecuteSkipsKrewAfterFailedBootstrap(t *testing.T) {
	env := testEnv(t, &fakeSource{})
	env.Bootstrap = func(context.Context) error { return errors.New("no network") }
	env.Krew = &krew.Krew{R: &runner.Fake{}, Root: env.Store.P.KrewRoot, Kubectl: "/b/kubectl"}
	p := plan.Plan{Actions: []plan.Action{
		{Kind: plan.BootstrapKrew},
		{Kind: plan.KrewInstall, Name: "ctx"},
		{Kind: plan.KrewUpgradeAll},
		{Kind: plan.InstallCLI, Name: "yq", To: "4.44.1"},
	}}
	res := Execute(context.Background(), env, p, nil)
	if len(res.Failed) != 3 || len(res.Done) != 1 || res.Done[0].Name != "yq" {
		t.Fatalf("%+v", res)
	}
}

func TestExecuteUnknownKindFails(t *testing.T) {
	env := testEnv(t, &fakeSource{})
	res := Execute(context.Background(), env, plan.Plan{Actions: []plan.Action{{Kind: "Bogus"}}}, nil)
	if len(res.Failed) != 1 || len(res.Done) != 0 {
		t.Fatalf("%+v", res)
	}
}

func TestExecuteDeactivateAndMoveAside(t *testing.T) {
	env := testEnv(t, &fakeSource{})
	ctx := context.Background()
	res := Execute(ctx, env, plan.Plan{Actions: []plan.Action{
		{Kind: plan.InstallCLI, Name: "yq", To: "4.44.1"},
		{Kind: plan.SwitchCLI, Name: "yq", To: "4.44.1"},
		{Kind: plan.DeactivateCLI, Name: "yq"},
	}}, nil)
	if len(res.Failed) != 0 {
		t.Fatalf("%+v", res.Failed)
	}
	bin := filepath.Join(env.Store.P.Bin, "yq")
	if _, err := os.Lstat(bin); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("link still there: %v", err)
	}
	if err := os.WriteFile(bin, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	res = Execute(ctx, env, plan.Plan{Actions: []plan.Action{{Kind: plan.MoveAside, Name: "yq", From: bin, To: bin + ".pre-dittybag"}}}, nil)
	if len(res.Failed) != 0 || len(res.Done) != 1 {
		t.Fatalf("%+v", res)
	}
	if _, err := os.Lstat(bin + ".pre-dittybag"); err != nil {
		t.Error(err)
	}
}

func TestExecuteKrewUpgradeDiff(t *testing.T) {
	env := testEnv(t, &fakeSource{})
	root := env.Store.P.KrewRoot
	receipt := func(name, ver string) {
		if err := os.MkdirAll(filepath.Join(root, "receipts"), 0o755); err != nil {
			t.Fatal(err)
		}
		body := "spec:\n  version: " + ver + "\n"
		if err := os.WriteFile(filepath.Join(root, "receipts", name+".yaml"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	receipt("ctx", "v0.9.4")
	receipt("ns", "v0.9.5")
	f := &runner.Fake{
		Results: map[string]runner.Result{
			"kubectl krew list":    {Stdout: "ctx\nns\n"},
			"kubectl krew upgrade": {},
		},
		OnRun: func(_ []string, _ string, args []string) {
			if len(args) > 1 && args[1] == "upgrade" {
				receipt("ns", "v0.9.6")
				receipt("ctx", "v0.9.5")
			}
		},
	}
	env.Krew = &krew.Krew{R: f, Root: root, Kubectl: "/b/kubectl"}
	res := Execute(context.Background(), env, plan.Plan{Actions: []plan.Action{{Kind: plan.KrewUpgradeAll}}}, nil)
	if len(res.Failed) != 0 || len(res.Done) != 2 {
		t.Fatalf("%+v", res)
	}
	want := []string{"upgraded krew plugin ctx v0.9.4 -> v0.9.5", "upgraded krew plugin ns v0.9.5 -> v0.9.6"}
	for i, a := range res.Done {
		if a.String() != want[i] {
			t.Errorf("done[%d] = %q, want %q", i, a, want[i])
		}
	}

	// Nothing changed: silent.
	f.OnRun = nil
	res = Execute(context.Background(), env, plan.Plan{Actions: []plan.Action{{Kind: plan.KrewUpgradeAll}}}, nil)
	if len(res.Failed) != 0 || len(res.Done) != 0 {
		t.Fatalf("expected silence: %+v", res)
	}
}

func TestExecuteHelmRefreshesAreSilent(t *testing.T) {
	env := testEnv(t, &fakeSource{})
	f := &runner.Fake{Results: map[string]runner.Result{
		"helm repo update":                        {},
		"helm plugin update diff":                 {},
		"helm repo add a http://a --force-update": {},
	}}
	env.Helm = &helm.Helm{R: f, Bin: "/b/helm"}
	res := Execute(context.Background(), env, plan.Plan{Actions: []plan.Action{
		{Kind: plan.HelmRepoAdd, Name: "a", Detail: "http://a"},
		{Kind: plan.HelmRepoUpdate},
		{Kind: plan.HelmPluginUpdate, Name: "diff"},
	}}, nil)
	if len(res.Failed) != 0 || len(res.Done) != 1 || res.Done[0].Kind != plan.HelmRepoAdd {
		t.Fatalf("%+v", res)
	}
}

func TestExecuteStopsWhenCancelled(t *testing.T) {
	env := testEnv(t, &fakeSource{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	res := Execute(ctx, env, plan.Plan{Actions: []plan.Action{{Kind: plan.InstallCLI, Name: "yq", To: "4.44.1"}}}, nil)
	if len(res.Failed) != 1 || len(res.Done) != 0 {
		t.Fatalf("%+v", res)
	}
}

func TestLockHeldReturnsErrLocked(t *testing.T) {
	p := testPaths(t)
	unlock, err := Lock(p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Lock(p); !errors.Is(err, ErrLocked) {
		t.Fatalf("second Lock err = %v, want ErrLocked", err)
	}
	unlock()
	unlock2, err := Lock(p)
	if err != nil {
		t.Fatalf("Lock after unlock: %v", err)
	}
	unlock2()
}

func TestSummaryRoundTrip(t *testing.T) {
	p := testPaths(t)
	got, err := ReadSummary(p)
	if err != nil || got != nil {
		t.Fatalf("absent summary = %v, %v", got, err)
	}
	want := Summary{At: time.Date(2026, 11, 27, 7, 0, 0, 0, time.UTC), Changes: 2, Failures: 1, Errors: []string{"k9s: boom"}}
	if err := WriteSummary(p, want); err != nil {
		t.Fatal(err)
	}
	got, err = ReadSummary(p)
	if err != nil || got == nil {
		t.Fatal(got, err)
	}
	if !got.At.Equal(want.At) || got.Changes != 2 || got.Failures != 1 || len(got.Errors) != 1 || got.Errors[0] != "k9s: boom" {
		t.Fatalf("%+v", got)
	}
}

// Every action that has its turn ends in exactly one terminal event, in plan
// order: Finished for a change or a failure, Unchanged for a refresh that
// changed nothing. Result and the Finished events stay as before.
func TestEveryActionEndsInATerminalEvent(t *testing.T) {
	env := testEnv(t, &fakeSource{})
	f := &runner.Fake{Results: map[string]runner.Result{
		"kubectl krew update":                     {},
		"kubectl krew list":                       {Stdout: "ctx v0.9.4\n"},
		"kubectl krew upgrade":                    {},
		"helm repo update":                        {},
		"helm plugin update diff":                 {},
		"helm repo add a http://a --force-update": {},
	}}
	env.Krew = &krew.Krew{R: f, Root: env.Store.P.KrewRoot, Kubectl: "/b/kubectl"}
	env.Helm = &helm.Helm{R: f, Bin: "/b/helm"}
	p := plan.Plan{Actions: []plan.Action{
		{Kind: plan.InstallCLI, Name: "yq", To: "4.44.1"},
		{Kind: plan.SwitchCLI, Name: "yq", To: "4.44.1"},
		{Kind: plan.KrewUpdateIndex},
		{Kind: plan.KrewUpgradeAll},
		{Kind: plan.HelmRepoAdd, Name: "a", Detail: "http://a"},
		{Kind: plan.HelmRepoUpdate},
		{Kind: plan.HelmPluginUpdate, Name: "diff"},
	}}
	var terminal []int
	var finished int
	res := Execute(context.Background(), env, p, func(e Event) {
		if e.Step < 0 || e.Step >= len(p.Actions) {
			t.Errorf("event %v: step %d out of range", e.Kind, e.Step)
			return
		}
		if e.Kind == Started || e.Kind == Progress {
			if p.Actions[e.Step] != e.Action {
				t.Errorf("step %d is %v, event names %v", e.Step, p.Actions[e.Step], e.Action)
			}
			return
		}
		if e.Kind == Finished {
			finished++
		}
		terminal = append(terminal, e.Step)
	})
	want := []int{0, 1, 2, 3, 4, 5, 6}
	if !reflect.DeepEqual(terminal, want) {
		t.Fatalf("terminal steps %v, want %v", terminal, want)
	}
	if len(res.Failed) != 0 || len(res.Done) != 3 || finished != 3 {
		t.Fatalf("result changed: %+v, %d finished", res, finished)
	}
}

// A krew upgrade that changed plugins reports each change on its own step;
// one that changed nothing ends Unchanged.
func TestUpgradeChangesShareTheirStep(t *testing.T) {
	env := testEnv(t, &fakeSource{})
	root := env.Store.P.KrewRoot
	receipt := func(name, ver string) {
		if err := os.MkdirAll(filepath.Join(root, "receipts"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "receipts", name+".yaml"), []byte("spec:\n  version: "+ver+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	receipt("ctx", "v0.9.4")
	receipt("ns", "v0.9.5")
	f := &runner.Fake{
		Results: map[string]runner.Result{"kubectl krew list": {Stdout: "ctx\nns\n"}, "kubectl krew upgrade": {}, "kubectl krew update": {}},
		OnRun: func(_ []string, _ string, args []string) {
			if len(args) > 1 && args[1] == "upgrade" {
				receipt("ns", "v0.9.6")
				receipt("ctx", "v0.9.5")
			}
		},
	}
	env.Krew = &krew.Krew{R: f, Root: root, Kubectl: "/b/kubectl"}
	p := plan.Plan{Actions: []plan.Action{{Kind: plan.KrewUpdateIndex}, {Kind: plan.KrewUpgradeAll}}}
	var got []string
	on := func(e Event) {
		if e.Kind == Finished || e.Kind == Unchanged {
			got = append(got, fmt.Sprintf("%d:%v:%s", e.Step, e.Kind == Unchanged, e.Action.Name))
		}
	}
	Execute(context.Background(), env, p, on)
	if s := fmt.Sprint(got); s != "[0:true: 1:false:ctx 1:false:ns]" {
		t.Fatalf("events %s", s)
	}
	got = nil
	f.OnRun = nil
	Execute(context.Background(), env, p, on)
	if s := fmt.Sprint(got); s != "[0:true: 1:true:]" {
		t.Fatalf("no change: events %s", s)
	}
}
