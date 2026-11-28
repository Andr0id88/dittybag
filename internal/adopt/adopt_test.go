package adopt

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/Andr0id88/dittybag/internal/catalog"
	"github.com/Andr0id88/dittybag/internal/config"
	"github.com/Andr0id88/dittybag/internal/helm"
	"github.com/Andr0id88/dittybag/internal/krew"
	"github.com/Andr0id88/dittybag/internal/probe"
	"github.com/Andr0id88/dittybag/internal/runner"
)

func loadCat(t *testing.T) *catalog.Catalog {
	t.Helper()
	c, err := catalog.Load()
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// lookOnly finds only the named binaries.
func lookOnly(names ...string) func(string) (string, error) {
	return func(n string) (string, error) {
		for _, x := range names {
			if x == n {
				return "/usr/bin/" + n, nil
			}
		}
		return "", errors.New("not found")
	}
}

func TestAdoptTracksMinorNeverLatest(t *testing.T) {
	f := &runner.Fake{Results: map[string]runner.Result{
		"kubectl version --client": {Stdout: "Client Version: v1.32.9\nKustomize Version: v5.5.0\n"},
		"k9s version --short":      {Stdout: "Version 0.50.3\n"},
		"stern --version":          {Stderr: "version: 1.31.0\n"},
	}}
	cfg, adopted, err := Adopt(context.Background(), loadCat(t), f, lookOnly("kubectl", "k9s", "stern"), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]config.Policy{
		"kubectl": {Kind: config.TrackMinor, Major: 1, Minor: 32},
		"k9s":     {Kind: config.TrackMinor, Major: 0, Minor: 50},
		"stern":   {Kind: config.TrackMinor, Major: 1, Minor: 31},
	}
	if !reflect.DeepEqual(cfg.CLIs, want) {
		t.Fatalf("got %+v", cfg.CLIs)
	}
	for n, p := range cfg.CLIs {
		if p.Kind == config.TrackLatest {
			t.Fatalf("%s adopted as latest", n)
		}
	}
	if cfg.Version != 1 {
		t.Fatalf("version %d", cfg.Version)
	}
	if !reflect.DeepEqual(adopted, []string{"cli:k9s", "cli:kubectl", "cli:stern"}) {
		t.Fatalf("adopted %v", adopted)
	}
}

func TestAdoptSkipsUnparseableVersion(t *testing.T) {
	f := &runner.Fake{Results: map[string]runner.Result{
		"kubectl version --client": {Stdout: "garbage\n"},
		"k9s version --short":      {Err: errors.New("exit 1")},
		"stern --version":          {Stdout: "version: 1.31.0\n"},
	}}
	cfg, adopted, err := Adopt(context.Background(), loadCat(t), f, lookOnly("kubectl", "k9s", "stern"), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.CLIs) != 1 || cfg.CLIs["stern"].Minor != 31 {
		t.Fatalf("got %+v", cfg.CLIs)
	}
	if !reflect.DeepEqual(adopted, []string{"cli:stern"}) {
		t.Fatalf("adopted %v", adopted)
	}
}

func TestAdoptKrewAndHelm(t *testing.T) {
	f := &runner.Fake{Results: map[string]runner.Result{
		"kubectl krew list":      {Stdout: "krew\nneat\nctx\n"},
		"helm repo list -o json": {Stdout: `[{"name":"jetstack","url":"https://charts.jetstack.io"}]`},
		"helm plugin list":       {Stdout: "NAME\tVERSION\tDESCRIPTION\ndiff\t3.9.0\tdiff plugin\n"},
	}}
	k := &krew.Krew{R: f, Root: t.TempDir(), Kubectl: "/b/kubectl"}
	h := &helm.Helm{R: f, Bin: "/b/helm"}
	cfg, adopted, err := Adopt(context.Background(), loadCat(t), f, lookOnly(), k, h)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(cfg.Krew.Plugins, []string{"ctx", "neat"}) {
		t.Fatalf("krew %v", cfg.Krew.Plugins)
	}
	if !reflect.DeepEqual(cfg.Helm.Repos, map[string]string{"jetstack": "https://charts.jetstack.io"}) {
		t.Fatalf("repos %v", cfg.Helm.Repos)
	}
	if v, ok := cfg.Helm.Plugins["diff"]; !ok || v != "" || len(cfg.Helm.Plugins) != 1 {
		t.Fatalf("plugins %v", cfg.Helm.Plugins)
	}
	want := []string{"helm-plugin:diff", "helm-repo:jetstack", "krew:ctx", "krew:neat"}
	if !reflect.DeepEqual(adopted, want) {
		t.Fatalf("adopted %v", adopted)
	}
	if len(cfg.CLIs) != 0 {
		t.Fatalf("clis %v", cfg.CLIs)
	}
}

func TestAdoptEmptyMachineGetsDefault(t *testing.T) {
	f := &runner.Fake{Results: map[string]runner.Result{
		"kubectl krew list":      {Stdout: "krew\n"},
		"helm repo list -o json": {Stdout: "[]"},
		"helm plugin list":       {Stdout: "NAME\tVERSION\tDESCRIPTION\n"},
	}}
	k := &krew.Krew{R: f, Root: t.TempDir(), Kubectl: "/b/kubectl"}
	h := &helm.Helm{R: f, Bin: "/b/helm"}
	cfg, adopted, err := Adopt(context.Background(), loadCat(t), f, lookOnly(), k, h)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(cfg, config.Default()) {
		t.Fatalf("got %+v", cfg)
	}
	if len(adopted) != 0 {
		t.Fatalf("adopted %v", adopted)
	}
}

func TestAdoptKrewListErrorFails(t *testing.T) {
	f := &runner.Fake{Results: map[string]runner.Result{
		"kubectl krew list": {Err: errors.New("boom")},
	}}
	k := &krew.Krew{R: f, Root: t.TempDir(), Kubectl: "/b/kubectl"}
	if _, _, err := Adopt(context.Background(), loadCat(t), f, lookOnly(), k, nil); err == nil {
		t.Fatal("want error")
	}
}

func TestAdoptHelmRepoErrorFails(t *testing.T) {
	f := &runner.Fake{Results: map[string]runner.Result{
		"helm repo list -o json": {Err: errors.New("boom")},
	}}
	h := &helm.Helm{R: f, Bin: "/b/helm"}
	if _, _, err := Adopt(context.Background(), loadCat(t), f, lookOnly(), nil, h); err == nil {
		t.Fatal("want error")
	}
}

type hangRunner struct{}

func (hangRunner) Run(ctx context.Context, _ []string, _ string, _ ...string) ([]byte, []byte, error) {
	<-ctx.Done()
	return nil, nil, ctx.Err()
}

func TestAdoptHungToolTimesOut(t *testing.T) {
	old := probe.Timeout
	probe.Timeout = 50 * time.Millisecond
	defer func() { probe.Timeout = old }()
	done := make(chan struct{})
	go func() {
		defer close(done)
		cfg, _, err := Adopt(context.Background(), loadCat(t), hangRunner{}, lookOnly("kubectl"), nil, nil)
		if err != nil || !reflect.DeepEqual(cfg, config.Default()) {
			t.Errorf("got %v, %v", cfg, err)
		}
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("hung")
	}
}

func TestAdoptSkipsSourceBuildVersion(t *testing.T) {
	f := &runner.Fake{Results: map[string]runner.Result{
		"kubectx --version": {Stdout: "v0.0.0+unknown\n"},
		"stern --version":   {Stdout: "version: 1.31.0\n"},
	}}
	cfg, adopted, err := Adopt(context.Background(), loadCat(t), f, lookOnly("kubectx", "stern"), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := cfg.CLIs["kubectx"]; ok || len(cfg.CLIs) != 1 {
		t.Fatalf("got %+v", cfg.CLIs)
	}
	if !reflect.DeepEqual(adopted, []string{"cli:stern"}) {
		t.Fatalf("adopted %v", adopted)
	}
}
