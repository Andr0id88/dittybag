package config

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const specExample = `version: 1
binDir: ~/.local/bin
clis:
  kubectl:  { pin: "1.34.2" }
  talosctl: { pin: "1.11.3" }
  k9s:      { track: latest }
  helm:     { track: "1.11" }
krew:
  plugins: [cnpg, neat, stern, tree, view-cert, virt, who-can]
helm:
  repos:
    jetstack: https://charts.jetstack.io
    cnpg:     https://cloudnative-pg.github.io/charts
  plugins:
    diff: https://github.com/databus23/helm-diff
`

func writeFile(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestRoundTrip(t *testing.T) {
	c, err := Load(writeFile(t, specExample))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	p1 := filepath.Join(dir, "sub", "a.yaml")
	if err := Save(p1, c); err != nil {
		t.Fatal(err)
	}
	c2, err := Load(p1)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(c, c2) {
		t.Fatalf("round trip differs:\n%+v\n%+v", c, c2)
	}
	p2 := filepath.Join(dir, "b.yaml")
	if err := Save(p2, c2); err != nil {
		t.Fatal(err)
	}
	b1, _ := os.ReadFile(p1)
	b2, _ := os.ReadFile(p2)
	if string(b1) != string(b2) {
		t.Fatalf("re-saved bytes differ:\n%s\n---\n%s", b1, b2)
	}
	s := string(b1)
	if !strings.Contains(s, `pin: "1.34.2"`) || !strings.Contains(s, "track: latest") || !strings.Contains(s, `track: "1.11"`) {
		t.Fatalf("unexpected output:\n%s", s)
	}
	fi, _ := os.Stat(p1)
	if fi.Mode().Perm() != 0o644 {
		t.Fatalf("mode %v", fi.Mode())
	}
}

func TestPolicyYAMLForms(t *testing.T) {
	c, err := Load(writeFile(t, specExample))
	if err != nil {
		t.Fatal(err)
	}
	if p := c.CLIs["kubectl"]; p.Kind != Pin || p.Pin != must(t, "1.34.2") {
		t.Fatalf("pin: %+v", p)
	}
	if p := c.CLIs["helm"]; p.Kind != TrackMinor || p.Major != 1 || p.Minor != 11 {
		t.Fatalf("track minor: %+v", p)
	}
	if p := c.CLIs["k9s"]; p.Kind != TrackLatest {
		t.Fatalf("latest: %+v", p)
	}
}

func TestBadTrack(t *testing.T) {
	_, err := Load(writeFile(t, "version: 1\nclis:\n  kubectl: {track: \"banana\"}\n"))
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("want ErrInvalid, got %v", err)
	}
	if !strings.Contains(err.Error(), "banana") || !strings.Contains(err.Error(), "kubectl") || !strings.Contains(err.Error(), "line 3") {
		t.Fatalf("message lacks detail: %v", err)
	}
}

func TestEmptyPolicyRejected(t *testing.T) {
	for _, body := range []string{
		"{}", `{pin: ""}`, `{pin: "1.34.2", track: latest}`,
		`{track: "1"}`, `{track: "1.2.3"}`, `{pin: "1.2"}`,
	} {
		_, err := Load(writeFile(t, "version: 1\nclis:\n  kubectl: "+body+"\n"))
		if !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: want ErrInvalid, got %v", body, err)
		}
	}
}

func TestUnknownTool(t *testing.T) {
	c, err := Load(writeFile(t, "version: 1\nclis:\n  kubctl: {pin: 1.2.3}\n"))
	if err != nil {
		t.Fatal(err)
	}
	err = c.Validate(func(string) bool { return false })
	if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "kubctl") {
		t.Fatalf("got %v", err)
	}
	if err := c.Validate(func(string) bool { return true }); err != nil {
		t.Fatal(err)
	}
}

func TestValidateVersionAndHelm(t *testing.T) {
	all := func(string) bool { return true }
	c := Default()
	c.Version = 2
	if err := c.Validate(all); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "2") {
		t.Fatalf("version: %v", err)
	}
	c = Default()
	c.Helm.Repos = map[string]string{"jetstack": ""}
	if err := c.Validate(all); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "jetstack") {
		t.Fatalf("repo: %v", err)
	}
	c = Default()
	c.Helm.Plugins = map[string]string{"diff": ""}
	if err := c.Validate(all); err != nil {
		t.Fatalf("empty plugin url must be allowed: %v", err)
	}
}

func TestDefault(t *testing.T) {
	c := Default()
	if c.Version != 1 || len(c.CLIs) != 4 {
		t.Fatalf("%+v", c)
	}
	for _, n := range []string{"kubectl", "helm", "k9s", "kubectx"} {
		if c.CLIs[n].Kind != TrackLatest {
			t.Errorf("%s not track latest", n)
		}
	}
}

func TestLoadMissing(t *testing.T) {
	_, err := Load(filepath.Join(t.TempDir(), "nope.yaml"))
	if !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("got %v", err)
	}
}

func TestUnknownTopLevelKeyRejected(t *testing.T) {
	_, err := Load(writeFile(t, "version: 1\nclis_typo: {}\n"))
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("got %v", err)
	}
	if !strings.Contains(err.Error(), "line 2") {
		t.Fatalf("no line: %v", err)
	}
}

func TestSaveAtomic(t *testing.T) {
	p := filepath.Join(t.TempDir(), "d", "config.yaml")
	if err := Save(p, Default()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p + ".tmp"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf(".tmp left behind: %v", err)
	}
}

func TestSaveKeepsSymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "dotfiles", "config.yaml")
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("version: 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "config", "config.yaml")
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	c := Default()
	if err := Save(link, c); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Lstat(link)
	if err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("config path is no longer a symlink: %v %v", fi.Mode(), err)
	}
	got, err := Load(target)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, c) {
		t.Fatalf("target holds %+v, want %+v", got, c)
	}
	if _, err := os.Stat(link + ".tmp"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf(".tmp left next to the link: %v", err)
	}
}

func TestSaveDanglingSymlink(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(dir, "config", "config.yaml")
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	// Relative target in a directory that does not exist yet (stow before the first save).
	if err := os.Symlink("../dotfiles/kgear/config.yaml", link); err != nil {
		t.Fatal(err)
	}
	if err := Save(link, Default()); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Lstat(link)
	if err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("config path is no longer a symlink: %v", err)
	}
	if _, err := Load(filepath.Join(dir, "dotfiles", "kgear", "config.yaml")); err != nil {
		t.Fatalf("target not written: %v", err)
	}
}

func TestPrereleasePinRoundTrips(t *testing.T) {
	c := &Config{Version: 1, CLIs: map[string]Policy{"talosctl": {Kind: Pin, Pin: must(t, "1.12.0-beta.1")}}}
	p := filepath.Join(t.TempDir(), "config.yaml")
	if err := Save(p, c); err != nil {
		t.Fatal(err)
	}
	got, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.CLIs, c.CLIs) {
		t.Fatalf("loaded %+v, want %+v", got.CLIs, c.CLIs)
	}
	for _, body := range []string{`{pin: "v1.2.3"}`, `{pin: "1.12.0-rc.1"}`} {
		if _, err := Load(writeFile(t, "version: 1\nclis:\n  kubectl: "+body+"\n")); err != nil {
			t.Errorf("%s: %v", body, err)
		}
	}
	for _, body := range []string{`{pin: "kustomize/v5.4.3"}`, `{pin: "1.2.3+build"}`, `{pin: "1.2.3-"}`, `{pin: "1.2.x"}`} {
		if _, err := Load(writeFile(t, "version: 1\nclis:\n  kubectl: "+body+"\n")); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: want ErrInvalid, got %v", body, err)
		}
	}
}

// Save writes through a unique temp file: a stale or foreign
// "config.yaml.tmp" is neither needed nor touched, and nothing is left over.
func TestSaveUsesUniqueTempFile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "config.yaml")
	// A directory where the old fixed temp name was: WriteFile on it fails.
	if err := os.Mkdir(p+".tmp", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := Save(p, Default()); err != nil {
		t.Fatalf("save next to a foreign .tmp: %v", err)
	}
	if fi, err := os.Stat(p + ".tmp"); err != nil || !fi.IsDir() {
		t.Fatalf("foreign .tmp touched: %v", err)
	}
	left, _ := filepath.Glob(filepath.Join(dir, ".config-*.tmp"))
	if len(left) != 0 {
		t.Fatalf("temp files left: %v", left)
	}
}

// A failed rename removes the temp file again.
func TestSaveCleansUpOnFailure(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "config.yaml")
	// A non-empty directory at the target makes the rename fail.
	if err := os.MkdirAll(filepath.Join(p, "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := Save(p, Default()); err == nil {
		t.Fatal("save over a directory succeeded")
	}
	left, _ := filepath.Glob(filepath.Join(dir, ".config-*.tmp"))
	if len(left) != 0 {
		t.Fatalf("temp files left: %v", left)
	}
}

func TestEqual(t *testing.T) {
	a := Default()
	b := Default()
	b.CLIs = map[string]Policy{}
	for k, v := range a.CLIs {
		b.CLIs[k] = v
	}
	if !Equal(a, b) {
		t.Error("copies differ")
	}
	b.Helm.Repos = map[string]string{} // empty and nil maps are the same config
	if !Equal(a, b) {
		t.Error("empty map differs from nil")
	}
	b.CLIs["k9s"] = Policy{Kind: TrackMinor, Major: 0, Minor: 50}
	if Equal(a, b) {
		t.Error("changed policy equal")
	}
	if Equal(a, nil) || Equal(nil, a) || !Equal(nil, nil) {
		t.Error("nil handling")
	}
}

func TestEqualIgnoresKrewOrder(t *testing.T) {
	a := &Config{Version: 1, Krew: KrewConfig{Plugins: []string{"b", "a"}}}
	b := &Config{Version: 1, Krew: KrewConfig{Plugins: []string{"a", "b"}}}
	if !Equal(a, b) {
		t.Error("plugin order matters")
	}
	if a.Krew.Plugins[0] != "b" {
		t.Error("Equal sorted its argument")
	}
}

func TestLoadRejectsAdditionalYAMLDocuments(t *testing.T) {
	for _, content := range []string{"version: 1\n---\nversion: 1\n", "version: 1\n---\n", "version: 1\n---\n[broken"} {
		if _, err := Load(writeFile(t, content)); !errors.Is(err, ErrInvalid) {
			t.Fatalf("accepted trailing document: %q; err %v", content, err)
		}
	}
}
