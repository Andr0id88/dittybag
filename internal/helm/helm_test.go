package helm

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/Andr0id88/dittybag/internal/runner"
)

func newHelm(res map[string]runner.Result) (Helm, *runner.Fake) {
	f := &runner.Fake{Results: res}
	return Helm{R: f, Bin: "/b/helm"}, f
}

func TestHelmReposExactNames(t *testing.T) {
	h, _ := newHelm(map[string]runner.Result{"helm repo list -o json": {Stdout: `[{"name":"kube-prometheus-stack","url":"https://x/y"},{"name":"b","url":"https://b"}]`}})
	got, err := h.Repos(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got["kube-prometheus-stack"] != "https://x/y" || got["b"] != "https://b" || len(got) != 2 {
		t.Fatalf("got %v", got)
	}
	if _, ok := got["kube"]; ok {
		t.Fatal("prefix name leaked")
	}
}

func TestHelmReposEmptyMessage(t *testing.T) {
	h, _ := newHelm(map[string]runner.Result{"helm repo list -o json": {Stderr: "Error: no repositories to show\n", Err: errors.New("exit 1")}})
	got, err := h.Repos(context.Background())
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("got %v, %v", got, err)
	}
}

func TestHelmReposOtherErrorIsError(t *testing.T) {
	h, _ := newHelm(map[string]runner.Result{"helm repo list -o json": {Stderr: "Error: permission denied", Err: errors.New("exit 1")}})
	got, err := h.Repos(context.Background())
	if err == nil || got != nil {
		t.Fatalf("got %v, %v", got, err)
	}
}

func TestHelmReposBadJSONIsError(t *testing.T) {
	h, _ := newHelm(map[string]runner.Result{"helm repo list -o json": {Stdout: "not json"}})
	if _, err := h.Repos(context.Background()); err == nil {
		t.Fatal("want error")
	}
}

func TestHelmRepoCommands(t *testing.T) {
	h, f := newHelm(map[string]runner.Result{
		"helm repo add r https://r --force-update": {},
		"helm repo remove r":                       {},
		"helm repo update":                         {},
	})
	ctx := context.Background()
	for _, err := range []error{h.AddRepo(ctx, "r", "https://r"), h.RemoveRepo(ctx, "r"), h.UpdateRepos(ctx)} {
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(f.Calls) != 3 {
		t.Fatalf("calls %v", f.Calls)
	}
}

func TestHelmPluginsParse(t *testing.T) {
	v3 := "NAME\tVERSION\tDESCRIPTION\ndiff\t3.9.4\tPreview helm upgrade changes as a diff\nsecrets\t4.5.0\tSecrets plugin\n"
	v4 := "NAME   \tVERSION\tTYPE        \tAPIVERSION\tPROVENANCE\tSOURCE\ndiff   \t3.12.0 \tcli/v1      \tv1        \tunknown   \tunknown\n"
	spaced := "NAME     VERSION  DESCRIPTION\ndiff     3.9.4    Preview helm upgrade changes\n"
	for name, c := range map[string]struct {
		out  string
		want map[string]string
	}{
		"v3":     {v3, map[string]string{"diff": "3.9.4", "secrets": "4.5.0"}},
		"v4":     {v4, map[string]string{"diff": "3.12.0"}},
		"spaced": {spaced, map[string]string{"diff": "3.9.4"}},
		"empty":  {"NAME\tVERSION\tDESCRIPTION\n", map[string]string{}},
	} {
		h, _ := newHelm(map[string]runner.Result{"helm plugin list": {Stdout: c.out}})
		got, err := h.Plugins(context.Background())
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %v, %v", name, got, err)
		}
	}
}

func TestHelmPluginsNoHeaderIsError(t *testing.T) {
	h, _ := newHelm(map[string]runner.Result{"helm plugin list": {Stdout: "garbage\n"}})
	if _, err := h.Plugins(context.Background()); err == nil {
		t.Fatal("want error")
	}
	h, _ = newHelm(map[string]runner.Result{"helm plugin list": {Err: errors.New("x")}})
	if _, err := h.Plugins(context.Background()); err == nil {
		t.Fatal("want error")
	}
}

func TestHelmPluginInstallVerifyFlagOnlyForV4(t *testing.T) {
	const url = "https://github.com/databus23/helm-diff"
	h, f := newHelm(map[string]runner.Result{
		"helm version --short":       {Stdout: "v3.19.0+g3d8990f\n"},
		"helm plugin install " + url: {},
	})
	if err := h.InstallPlugin(context.Background(), url); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(f.Calls, []string{"helm version --short", "helm plugin install " + url}) {
		t.Fatalf("v3 calls %v", f.Calls)
	}
	h, f = newHelm(map[string]runner.Result{
		"helm version --short":                      {Stdout: "v4.0.1+gabc\n"},
		"helm plugin install --verify=false " + url: {},
	})
	if err := h.InstallPlugin(context.Background(), url); err != nil {
		t.Fatal(err)
	}
	if len(f.Calls) != 2 {
		t.Fatalf("v4 calls %v", f.Calls)
	}
}

func TestHelmPluginUpdateUninstall(t *testing.T) {
	h, f := newHelm(map[string]runner.Result{"helm plugin update diff": {}, "helm plugin uninstall diff": {}})
	ctx := context.Background()
	if err := h.UpdatePlugin(ctx, "diff"); err != nil {
		t.Fatal(err)
	}
	if err := h.UninstallPlugin(ctx, "diff"); err != nil {
		t.Fatal(err)
	}
	if len(f.Calls) != 2 {
		t.Fatalf("%v", f.Calls)
	}
}
