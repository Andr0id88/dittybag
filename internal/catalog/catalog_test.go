package catalog

import (
	"strings"
	"testing"
)

func load(t *testing.T) *Catalog {
	t.Helper()
	c, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return c
}

func TestEveryToolHasOneChecksumSource(t *testing.T) {
	for _, tool := range load(t).Tools() {
		if (tool.Checksum.File == "") == (tool.Checksum.URL == "") {
			t.Errorf("%s: want exactly one checksum source, got %+v", tool.Name, tool.Checksum)
		}
	}
}

func TestEveryToolRendersAllTargets(t *testing.T) {
	for _, tool := range load(t).Tools() {
		for _, tg := range Targets {
			if !tool.Supports(tg) {
				continue
			}
			r, err := tool.Render("v1.2.3", tg)
			if err != nil {
				t.Errorf("%s %v: %v", tool.Name, tg, err)
				continue
			}
			for field, v := range map[string]string{"AssetName": r.AssetName, "URL": r.URL, "SumURL": r.SumURL} {
				if v == "" {
					t.Errorf("%s %v: empty %s", tool.Name, tg, field)
				}
				if strings.Contains(v, "<no value>") || strings.Contains(v, "{{") {
					t.Errorf("%s %v: unrendered %s %q", tool.Name, tg, field, v)
				}
			}
			if strings.Contains(r.BinPath, "<no value>") || strings.Contains(r.BinPath, "{{") {
				t.Errorf("%s %v: unrendered BinPath %q", tool.Name, tg, r.BinPath)
			}
			if tool.Archive != "none" && r.BinPath == "" {
				t.Errorf("%s %v: archive tool without BinPath", tool.Name, tg)
			}
		}
	}
}

func TestRenderTalosctl(t *testing.T) {
	tool, ok := load(t).Get("talosctl")
	if !ok {
		t.Fatal("talosctl missing")
	}
	r, err := tool.Render("v1.11.3", Target{"linux", "amd64"})
	if err != nil {
		t.Fatal(err)
	}
	if want := "https://github.com/siderolabs/talos/releases/download/v1.11.3/talosctl-linux-amd64"; r.URL != want {
		t.Errorf("URL = %q, want %q", r.URL, want)
	}
	if !r.SumIsFile {
		t.Error("SumIsFile = false, want true")
	}
	if !strings.HasSuffix(r.SumURL, "/v1.11.3/sha256sum.txt") {
		t.Errorf("SumURL = %q", r.SumURL)
	}
}

func TestRenderKubectl(t *testing.T) {
	tool, _ := load(t).Get("kubectl")
	r, err := tool.Render("v1.34.2", Target{"darwin", "arm64"})
	if err != nil {
		t.Fatal(err)
	}
	if want := "https://dl.k8s.io/release/v1.34.2/bin/darwin/arm64/kubectl"; r.URL != want {
		t.Errorf("URL = %q, want %q", r.URL, want)
	}
	if r.SumURL != r.URL+".sha256" || r.SumIsFile {
		t.Errorf("SumURL = %q SumIsFile = %v", r.SumURL, r.SumIsFile)
	}
}

func TestRenderMaps(t *testing.T) {
	c := load(t)
	k9s, _ := c.Get("k9s")
	r, err := k9s.Render("v0.51.0", Target{"linux", "arm64"})
	if err != nil {
		t.Fatal(err)
	}
	if r.AssetName != "k9s_Linux_arm64.tar.gz" {
		t.Errorf("k9s asset = %q", r.AssetName)
	}
	kx, _ := c.Get("kubectx")
	r, _ = kx.Render("v0.11.0", Target{"linux", "amd64"})
	if r.AssetName != "kubectx_v0.11.0_linux_x86_64.tar.gz" {
		t.Errorf("kubectx asset = %q", r.AssetName)
	}
	h, _ := c.Get("helm")
	r, _ = h.Render("v3.19.0", Target{"linux", "amd64"})
	if r.URL != "https://get.helm.sh/helm-v3.19.0-linux-amd64.tar.gz" || r.BinPath != "linux-amd64/helm" ||
		r.SumURL != r.URL+".sha256sum" {
		t.Errorf("helm render = %+v", r)
	}
}

func TestRenderKustomizePrefixedTag(t *testing.T) {
	tool, _ := load(t).Get("kustomize")
	if tool.TagPrefix != "kustomize/" {
		t.Fatalf("TagPrefix = %q", tool.TagPrefix)
	}
	r, err := tool.Render("kustomize/v5.8.3", Target{"linux", "amd64"})
	if err != nil {
		t.Fatal(err)
	}
	if r.AssetName != "kustomize_v5.8.3_linux_amd64.tar.gz" {
		t.Errorf("asset = %q", r.AssetName)
	}
	want := "https://github.com/kubernetes-sigs/kustomize/releases/download/kustomize%2Fv5.8.3/kustomize_v5.8.3_linux_amd64.tar.gz"
	if r.URL != want {
		t.Errorf("URL = %q, want %q", r.URL, want)
	}
	if !strings.HasSuffix(r.SumURL, "/kustomize%2Fv5.8.3/checksums.txt") {
		t.Errorf("SumURL = %q", r.SumURL)
	}
}

func TestRenderUnsupportedTarget(t *testing.T) {
	tool := Tool{Name: "x", Unsupported: []string{"darwin/amd64"}}
	if tool.Supports(Target{"darwin", "amd64"}) || !tool.Supports(Target{"linux", "amd64"}) {
		t.Error("Supports wrong")
	}
	if _, err := tool.Render("v1.0.0", Target{"darwin", "amd64"}); err == nil {
		t.Error("Render on unsupported target: want error")
	}
}

func TestByBinaryAndToolsSorted(t *testing.T) {
	c := load(t)
	k, ok := c.ByBinary("kubens")
	if !ok || k.Name != "kubens" || k.Repo != "ahmetb/kubectx" {
		t.Errorf("ByBinary(kubens) = %+v, %v", k, ok)
	}
	if k, ok := c.ByBinary("kubectx"); !ok || k.Name != "kubectx" {
		t.Errorf("ByBinary(kubectx) = %+v, %v", k, ok)
	}
	if _, ok := c.ByBinary("nope"); ok {
		t.Error("ByBinary(nope) found")
	}
	ts := c.Tools()
	for i := 1; i < len(ts); i++ {
		if ts[i-1].Name >= ts[i].Name {
			t.Errorf("Tools not sorted: %s before %s", ts[i-1].Name, ts[i].Name)
		}
	}
}

func TestCatalogCoversSpecSet(t *testing.T) {
	c := load(t)
	for _, n := range []string{"kubectl", "helm", "k9s", "talosctl", "kubectx", "kubens", "kustomize", "stern", "flux", "argocd", "cilium", "velero", "kubeseal", "cmctl", "yq", "kind", "kubeconform", "kyverno"} {
		if _, ok := c.Get(n); !ok {
			t.Errorf("missing %s", n)
		}
	}
}

func TestRenderYqBSDChecksum(t *testing.T) {
	tool, ok := load(t).Get("yq")
	if !ok {
		t.Fatal("yq missing")
	}
	r, err := tool.Render("v4.54.3", Target{"darwin", "arm64"})
	if err != nil {
		t.Fatal(err)
	}
	if r.AssetName != "yq_darwin_arm64.tar.gz" || r.Format != "bsd" || !r.SumIsFile ||
		r.SumURL != "https://github.com/mikefarah/yq/releases/download/v4.54.3/checksums-bsd" {
		t.Errorf("yq render = %+v", r)
	}
	k, _ := load(t).Get("kubectl")
	if r, _ := k.Render("v1.34.2", Target{"linux", "amd64"}); r.Format != "" {
		t.Errorf("kubectl Format = %q", r.Format)
	}
}

func TestLoadRejectsBadChecksumFormat(t *testing.T) {
	old := catalogYAML
	defer func() { catalogYAML = old }()
	catalogYAML = []byte("tools:\n  - {name: x, repo: o/r, asset: a, archive: none, checksum: {file: s, format: sri}}\n")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "format") {
		t.Errorf("err = %v", err)
	}
}
