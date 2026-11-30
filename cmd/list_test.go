package cmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/Andr0id88/dittybag/internal/catalog"
	"github.com/Andr0id88/dittybag/internal/github"
	"github.com/Andr0id88/dittybag/internal/paths"
	"github.com/Andr0id88/dittybag/internal/runner"
	"github.com/Andr0id88/dittybag/internal/store"
	"github.com/Andr0id88/dittybag/internal/version"
)

func runListT(t *testing.T, d *Deps, all, offline bool) (int, string, string) {
	t.Helper()
	var o, e bytes.Buffer
	code := runList(context.Background(), d, all, offline, &o, &e)
	return code, o.String(), e.String()
}

// rows splits a table into cells (columns are separated by 2+ spaces).
func rows(out string) [][]string {
	sep := regexp.MustCompile(`\s{2,}`)
	var r [][]string
	for _, l := range strings.Split(strings.TrimRight(out, "\n"), "\n") {
		r = append(r, sep.Split(strings.TrimSpace(l), -1))
	}
	return r
}

const listCfg = "version: 1\nclis:\n  k9s: {track: latest}\n  talosctl: {pin: 1.11.3}\n" +
	"  yq: {track: \"4.44\"}\n  kubectl: {pin: 1.34.2}\n"

func listDeps(t *testing.T) (*Deps, *fakeSrc) {
	t.Helper()
	src := &fakeSrc{versions: map[string][]string{
		"k9s":      {"0.50.5", "0.50.6", "0.50.7", "1.0.0"},
		"talosctl": {"1.11.3", "1.11.5", "1.12.0", "1.13.0-beta.1", "2.0.0"},
		"yq":       {"4.44.1", "4.45.0"},
		"kubectl":  {"1.34.2"},
	}}
	d := testDeps(t, listCfg, src)
	install(t, d, src, "k9s", "0.50.5")
	install(t, d, src, "k9s", "0.50.6")
	install(t, d, src, "talosctl", "1.11.3")
	return d, src
}

func TestListColumns(t *testing.T) {
	d, _ := listDeps(t)
	code, out, errOut := runListT(t, d, false, false)
	if code != 0 || errOut != "" {
		t.Fatalf("code=%d err=%q out=%q", code, errOut, out)
	}
	want := [][]string{
		{"TOOL", "POLICY", "ACTIVE", "INSTALLED", "LATEST"},
		{"k9s", "latest", "0.50.6", "0.50.6, 0.50.5", "0.50.7"},
		{"kubectl", "pin 1.34.2", "-", "-", "-"},
		// A pin names the newest stable release of its major, as the TUI does.
		{"talosctl", "pin 1.11.3", "1.11.3", "1.11.3", "(1.12.0)"},
		{"yq", "4.44.x", "-", "-", "4.44.1"},
	}
	if got := rows(out); !slices.EqualFunc(got, want, slices.Equal) {
		t.Fatalf("got\n%s\nwant %q", out, want)
	}
}

func TestListOfflineNeverLooksUp(t *testing.T) {
	d, src := listDeps(t)
	src.versErr = errors.New("network used")
	code, out, errOut := runListT(t, d, false, true)
	if code != 0 || errOut != "" {
		t.Fatalf("code=%d err=%q", code, errOut)
	}
	r := rows(out)
	if !slices.Equal(r[0], []string{"TOOL", "POLICY", "ACTIVE", "INSTALLED"}) || !slices.Equal(r[1], []string{"k9s", "latest", "0.50.6", "0.50.6, 0.50.5"}) {
		t.Fatalf("out=\n%s", out)
	}
}

func TestListLookupFailure(t *testing.T) {
	d, src := listDeps(t)
	src.versErr = errors.New("github: boom")
	code, out, errOut := runListT(t, d, false, false)
	if code != 1 || !strings.Contains(errOut, "dittybag: k9s: github: boom") {
		t.Fatalf("code=%d err=%q", code, errOut)
	}
	if r := rows(out); len(r) != 5 || r[1][4] != "-" || r[3][2] != "1.11.3" {
		t.Fatalf("out=\n%s", out)
	}
}

func TestListAllShowsCatalogAndSystemCopies(t *testing.T) {
	d, _ := listDeps(t)
	d.SysLookPath = func(n string) (string, error) {
		if n == "helm" {
			return "/usr/bin/helm", nil
		}
		return "", errors.New("not found")
	}
	d.Runner = &runner.Fake{Results: map[string]runner.Result{"helm version --short": {Stdout: "v3.19.0+gabc\n"}}}
	code, out, errOut := runListT(t, d, true, false)
	if code != 0 || errOut != "" {
		t.Fatalf("code=%d err=%q", code, errOut)
	}
	r := rows(out)
	if len(r) != len(d.Catalog.Tools())+1 {
		t.Fatalf("%d rows:\n%s", len(r), out)
	}
	var helm, stern []string
	for _, row := range r {
		switch row[0] {
		case "helm":
			helm = row
		case "stern":
			stern = row
		}
	}
	if !slices.Equal(helm, []string{"helm", "-", "3.19.0 (system)", "-", "-"}) {
		t.Errorf("helm row %q", helm)
	}
	if !slices.Equal(stern, []string{"stern", "-", "-", "-", "-"}) {
		t.Errorf("stern row %q", stern)
	}
}

func TestListConfigError(t *testing.T) {
	d := &Deps{Paths: paths.Paths{Config: "/c/dittybag"}, CfgErr: fmt.Errorf("open: %w", fs.ErrNotExist)}
	code, out, errOut := runListT(t, d, false, false)
	if code != 2 || out != "" || !strings.Contains(errOut, "no config at /c/dittybag/config.yaml") {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
}

func runOutdatedT(t *testing.T, d *Deps) (int, string, string) {
	t.Helper()
	var o, e bytes.Buffer
	code := runOutdated(context.Background(), d, &o, &e)
	return code, o.String(), e.String()
}

func TestOutdatedLines(t *testing.T) {
	src := &fakeSrc{versions: map[string][]string{
		"k9s":      {"0.50.6", "0.50.7", "1.0.0"},
		"helm":     {"3.19.6", "4.0.1"},
		"yq":       {"4.45.0"},
		"stern":    {"1.30.0"},
		"talosctl": {"1.11.3", "1.11.5"},
	}}
	cfg := "version: 1\nclis:\n  k9s: {track: latest}\n  helm: {track: latest}\n  yq: {track: latest}\n" +
		"  stern: {track: latest}\n  talosctl: {pin: 1.11.3}\n"
	d := testDeps(t, cfg, src)
	install(t, d, src, "k9s", "0.50.6")
	install(t, d, src, "helm", "3.19.6")
	install(t, d, src, "stern", "1.30.0")
	install(t, d, src, "talosctl", "1.11.3")
	code, out, errOut := runOutdatedT(t, d)
	want := "helm 3.19.6 (major 4.0.1 available)\n" +
		"k9s 0.50.6 -> 0.50.7 (major 1.0.0 available)\n" +
		"yq (not installed) -> 4.45.0\n"
	if code != 0 || out != want || errOut != "" {
		t.Fatalf("code=%d err=%q out:\n%s\nwant:\n%s", code, errOut, out, want)
	}
	if activeOf(t, d, "k9s") != "0.50.6" {
		t.Error("outdated changed something")
	}
}

func TestOutdatedLookupFailure(t *testing.T) {
	src := &fakeSrc{versErr: errors.New("github: boom")}
	d := testDeps(t, k9sLatest, src)
	code, out, errOut := runOutdatedT(t, d)
	if code != 1 || out != "" || !strings.Contains(errOut, "dittybag: k9s: github: boom") {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	d = &Deps{Paths: paths.Paths{Config: "/c"}, CfgErr: fmt.Errorf("open: %w", fs.ErrNotExist)}
	if code, _, _ := runOutdatedT(t, d); code != 2 {
		t.Fatalf("config missing: code=%d", code)
	}
}

func TestCompleteToolNames(t *testing.T) {
	cat, err := catalog.Load()
	if err != nil {
		t.Fatal(err)
	}
	got := completeTools(cat, "kub")
	for _, w := range []string{"kubectl", "kubectx", "kubens"} {
		if !slices.Contains(got, w) {
			t.Errorf("%v lacks %s", got, w)
		}
	}
	if slices.Contains(got, "k9s") {
		t.Errorf("%v has k9s", got)
	}
}

// completionHome makes a HOME with k9s 0.50.6 installed and a cached
// release list; the API server is gone before completion runs.
func completionHome(t *testing.T) func(string) string {
	t.Helper()
	env := map[string]string{"HOME": t.TempDir()}
	getenv := func(k string) string { return env[k] }
	p, err := paths.Resolve(getenv)
	if err != nil {
		t.Fatal(err)
	}
	cat, _ := catalog.Load()
	k9s, _ := cat.Get("k9s")
	if err := (store.Store{P: p}).Download(context.Background(), &fakeSrc{}, k9s, version.V{Minor: 50, Patch: 6}, catalog.Target{OS: "linux", Arch: "amd64"}, nil); err != nil {
		t.Fatal(err)
	}
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"e"`)
		fmt.Fprint(w, `[{"tag_name":"v0.51.0-rc.1","prerelease":true},{"tag_name":"v0.50.7"},{"tag_name":"v0.50.6"},{"tag_name":"v0.49.2"}]`)
	}))
	gh := &github.Client{BaseURL: api.URL, CacheDir: p.Cache}
	if _, err := gh.Releases(context.Background(), k9s.Repo); err != nil {
		t.Fatal(err)
	}
	api.Close()
	return getenv
}

func TestCompleteVersionsFromCacheOnly(t *testing.T) {
	getenv := completionHome(t)
	if got, want := completeVersions(getenv, "k9s", ""), []string{"0.50.6", "0.50", "0.49", "latest"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := completeVersions(getenv, "k9s", "0.4"); !slices.Equal(got, []string{"0.49"}) {
		t.Errorf("prefix 0.4: %q", got)
	}
	// No cache: only what is installed (nothing) and latest.
	if got := completeVersions(getenv, "yq", ""); !slices.Equal(got, []string{"latest"}) {
		t.Errorf("yq: %q", got)
	}
	if got := completeVersions(getenv, "nope", ""); got != nil {
		t.Errorf("unknown tool: %q", got)
	}
}

func TestCommandCompletion(t *testing.T) {
	getenv := completionHome(t)
	call := func(c *cobra.Command, args []string, toComplete string) []string {
		got, dir := c.ValidArgsFunction(c, args, toComplete)
		if dir != cobra.ShellCompDirectiveNoFileComp {
			t.Errorf("directive %v", dir)
		}
		var out []string
		for _, s := range got {
			out = append(out, string(s))
		}
		return out
	}
	use := newUseCmd(getenv)
	if got := call(use, nil, "k9"); !slices.Equal(got, []string{"k9s"}) {
		t.Errorf("use tool: %q", got)
	}
	if got := call(use, []string{"k9s"}, "0.5"); !slices.Equal(got, []string{"0.50.6", "0.50"}) {
		t.Errorf("use version: %q", got)
	}
	if got := call(use, []string{"k9s", "0.50"}, ""); len(got) != 0 {
		t.Errorf("third arg: %q", got)
	}
	inst := newInstallCmd(getenv)
	if got := call(inst, []string{"yq"}, "k9s@0.4"); !slices.Equal(got, []string{"k9s@0.49"}) {
		t.Errorf("install version: %q", got)
	}
	if got := call(newRemoveCmd(getenv), nil, "k9"); !slices.Equal(got, []string{"k9s"}) {
		t.Errorf("remove: %q", got)
	}
}

// A store that cannot be read is an error even offline, never an empty row.
func TestListStoreReadFailureIsAnError(t *testing.T) {
	d, _ := listDeps(t)
	if err := os.MkdirAll(filepath.Join(d.Paths.Data, "tools"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d.Paths.Data, "tools", "yq"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, offline := range []bool{true, false} {
		code, _, errOut := runListT(t, d, false, offline)
		if code != 1 || !strings.Contains(errOut, "dittybag: yq: ") {
			t.Errorf("offline=%v: code=%d err=%q", offline, code, errOut)
		}
	}
}
