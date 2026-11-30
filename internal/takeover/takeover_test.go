package takeover

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/Andr0id88/dittybag/internal/catalog"
	"github.com/Andr0id88/dittybag/internal/config"
	"github.com/Andr0id88/dittybag/internal/paths"
	"github.com/Andr0id88/dittybag/internal/store"
)

type fixture struct {
	t    *testing.T
	home string
	root string // stands in for / : system dirs live below it
	env  Env
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	root := t.TempDir()
	home := filepath.Join(root, "home", "you")
	p := paths.Paths{
		Home: home, Config: filepath.Join(home, ".config", "dittybag"),
		Data: filepath.Join(home, ".local", "share", "dittybag"),
		Bin:  filepath.Join(home, ".local", "bin"),
	}
	if err := os.MkdirAll(p.Bin, 0o755); err != nil {
		t.Fatal(err)
	}
	cat, err := catalog.Load()
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, home: home, root: root}
	f.env = Env{
		Home: home, Bin: p.Bin, Shell: "/bin/zsh", GOOS: "linux",
		Store: store.Store{P: p}, Catalog: cat,
		Config:   &config.Config{Version: 1, CLIs: map[string]config.Policy{}},
		Writable: func(string) bool { return false },
	}
	return f
}

// dir is a system dir below the fixture root, created on first use.
func (f *fixture) dir(rel string) string {
	f.t.Helper()
	d := filepath.Join(f.root, rel)
	if err := os.MkdirAll(d, 0o755); err != nil {
		f.t.Fatal(err)
	}
	return d
}

func (f *fixture) exe(path string) string {
	f.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o755); err != nil {
		f.t.Fatal(err)
	}
	return path
}

// managed installs tool at version v the way the store does and configures it.
func (f *fixture) managed(tool, v string) {
	f.t.Helper()
	t, ok := f.env.Catalog.Get(tool)
	if !ok {
		f.t.Fatalf("unknown tool %s", tool)
	}
	for _, b := range t.Binaries {
		target := f.exe(filepath.Join(f.env.Store.P.ToolDir(tool, v), b))
		if err := os.Symlink(target, filepath.Join(f.env.Bin, b)); err != nil {
			f.t.Fatal(err)
		}
	}
	f.configure(tool)
}

func (f *fixture) configure(tool string) {
	f.env.Config.CLIs[tool] = config.Policy{Kind: config.TrackLatest}
}

func (f *fixture) path(dirs ...string) { f.env.Path = strings.Join(dirs, string(os.PathListSeparator)) }

func (f *fixture) build() Plan {
	f.t.Helper()
	p, err := Build(context.Background(), f.env)
	if err != nil {
		f.t.Fatal(err)
	}
	return p
}

// render is the printed plan with wrapped commands joined back into one
// line: temp dir paths are long, wrapping has its own test.
func (f *fixture) render() string {
	f.t.Helper()
	return continuation.ReplaceAllString(Render(f.build()), " ")
}

var continuation = regexp.MustCompile(` \\\n +`)

// owners is a fake owner probe keyed by path.
type owners map[string]Owner

func (o owners) probe(_ context.Context, path string) (Owner, error) {
	if ow, ok := o[path]; ok {
		if ow.Package == "ERR" {
			return Owner{}, errors.New("probe failed")
		}
		return ow, nil
	}
	return Owner{}, nil
}

func TestUnownedCopiesGoToSudoRmWithVersionedLeftovers(t *testing.T) {
	f := newFixture(t)
	f.managed("kubectl", "1.34.2")
	f.managed("helm", "3.19.0")
	f.managed("talosctl", "1.12.2")
	usr := f.dir("usr/local/bin")
	for _, n := range []string{"helm", "kubectl", "talosctl", "talosctl-1-12-1", "talosctl-1-12-2", "talosctl-other"} {
		f.exe(filepath.Join(usr, n))
	}
	f.path(usr, f.env.Bin)
	got := f.render()
	want := "# dittybag manages these now; remove the old copies so they stop shadowing it.\n" +
		"\n" +
		"# 1. Manual installs\n" +
		"sudo rm " + filepath.Join(usr, "helm") + " "
	if !strings.HasPrefix(got, want) {
		t.Fatalf("got:\n%s\nwant prefix:\n%s", got, want)
	}
	for _, n := range []string{"talosctl", "talosctl-1-12-1", "talosctl-1-12-2"} {
		if !strings.Contains(got, filepath.Join(usr, n)) {
			t.Fatalf("missing %s:\n%s", n, got)
		}
	}
	if strings.Contains(got, "talosctl-other") {
		t.Fatalf("talosctl-other is not a versioned leftover:\n%s", got)
	}
	if strings.Contains(got, "PATH") && strings.Contains(got, "export") {
		t.Fatalf("no PATH step expected:\n%s", got)
	}
	if !strings.HasSuffix(got, "\n# Afterwards, `dittybag doctor` should show no shadowed binaries.\n") {
		t.Fatalf("missing closing line:\n%s", got)
	}
}

func TestLongRmListWrapsWithContinuation(t *testing.T) {
	var args []string
	for _, n := range []string{"helm", "kubectl", "talosctl", "talosctl-1-12-1", "talosctl-1-12-2", "talosctl-1-12-3"} {
		args = append(args, "/usr/local/bin/"+n)
	}
	got := wrapCommand("sudo rm", args)
	want := "sudo rm /usr/local/bin/helm /usr/local/bin/kubectl /usr/local/bin/talosctl \\\n" +
		"        /usr/local/bin/talosctl-1-12-1 /usr/local/bin/talosctl-1-12-2 \\\n" +
		"        /usr/local/bin/talosctl-1-12-3\n"
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
	// A word longer than the width still gets a line of its own.
	long := "/" + strings.Repeat("x", 90)
	got = wrapCommand("rm", []string{"/a", long, "/b"})
	if got != "rm /a \\\n   "+long+" \\\n   /b\n" {
		t.Fatalf("got:\n%s", got)
	}
}

func TestWritableDirAndHomeUseRmWithoutSudo(t *testing.T) {
	f := newFixture(t)
	f.managed("kubectl", "1.34.2")
	f.managed("helm", "3.19.0")
	mine := f.exe(filepath.Join(f.home, "bin", "kubectl"))
	opt := f.dir("opt/tools")
	f.exe(filepath.Join(opt, "helm"))
	f.env.Writable = func(d string) bool { return d == opt }
	f.path(filepath.Dir(mine), opt, f.env.Bin)
	got := f.render()
	want := "rm " + filepath.Join(f.home, "bin", "kubectl") + " " + filepath.Join(opt, "helm") + "\n"
	if !strings.Contains(got, want) || strings.Contains(got, "sudo") {
		t.Fatalf("got:\n%s\nwant line %q", got, want)
	}
}

func TestPackageManagedCopiesGroupedAndDeduplicated(t *testing.T) {
	f := newFixture(t)
	f.managed("k9s", "0.50.6")
	f.managed("yq", "4.48.1")
	f.managed("kubectl", "1.34.2")
	usr := f.dir("usr/bin")
	bin := f.dir("bin")
	local := f.dir("usr/local/bin")
	f.exe(filepath.Join(usr, "k9s"))
	f.exe(filepath.Join(bin, "k9s"))
	f.exe(filepath.Join(usr, "yq"))
	f.exe(filepath.Join(local, "kubectl"))
	dnf := "sudo dnf remove"
	f.env.Owner = owners{
		filepath.Join(usr, "k9s"): {Remove: dnf, Package: "k9s"},
		filepath.Join(bin, "k9s"): {Remove: dnf, Package: "k9s"},
		filepath.Join(usr, "yq"):  {Remove: dnf, Package: "yq"},
	}.probe
	f.path(local, usr, bin, f.env.Bin)
	got := f.render()
	want := "# dittybag manages these now; remove the old copies so they stop shadowing it.\n" +
		"\n" +
		"# 1. Manual installs\n" +
		"sudo rm " + filepath.Join(local, "kubectl") + "\n" +
		"\n" +
		"# 2. Package-managed copies\n" +
		"sudo dnf remove k9s yq\n" +
		"\n" +
		"# Afterwards, `dittybag doctor` should show no shadowed binaries.\n"
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestPackagesOnlyNumberedFromOne(t *testing.T) {
	f := newFixture(t)
	f.managed("k9s", "0.50.6")
	f.managed("kubectl", "1.34.2")
	usr := f.dir("usr/bin")
	f.exe(filepath.Join(usr, "k9s"))
	f.exe(filepath.Join(usr, "kubectl"))
	f.env.Owner = owners{
		filepath.Join(usr, "k9s"):     {Remove: "sudo apt remove", Package: "k9s"},
		filepath.Join(usr, "kubectl"): {Remove: "brew uninstall", Package: "kubernetes-cli"},
	}.probe
	f.path(usr, f.env.Bin)
	got := f.render()
	for _, want := range []string{"# 1. Package-managed copies\n", "sudo apt remove k9s\n", "\nbrew uninstall kubernetes-cli\n"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "sudo brew") || strings.Contains(got, "Manual installs") {
		t.Fatalf("got:\n%s", got)
	}
}

func TestUnknownOwnerIsCommentedAndRemovedByHand(t *testing.T) {
	f := newFixture(t)
	f.managed("kubectl", "1.34.2")
	usr := f.dir("usr/bin")
	p := f.exe(filepath.Join(usr, "kubectl"))
	f.env.Owner = owners{p: {Package: "ERR"}}.probe
	f.path(usr, f.env.Bin)
	got := f.render()
	for _, want := range []string{
		"# could not determine owner of " + p + "; check before removing\n",
		"sudo rm " + p + "\n",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q:\n%s", want, got)
		}
	}
}

func TestToolWithoutActiveVersionIsNotListed(t *testing.T) {
	f := newFixture(t)
	f.managed("kubectl", "1.34.2")
	f.configure("helm") // configured but nothing installed yet
	usr := f.dir("usr/local/bin")
	f.exe(filepath.Join(usr, "helm"))
	f.exe(filepath.Join(usr, "k9s")) // not configured at all
	f.path(usr, f.env.Bin)
	got := f.render()
	want := "Nothing to take over: every managed tool already resolves to " + f.env.Bin + ".\n"
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
	if !f.build().Empty() {
		t.Fatal("plan should be empty")
	}
}

func TestManagedUserSymlinkIsNotACopy(t *testing.T) {
	f := newFixture(t)
	f.managed("kubectl", "1.34.2")
	mine := f.dir("home/you/bin")
	if err := os.Symlink(filepath.Join(f.env.Bin, "kubectl"), filepath.Join(mine, "kubectl")); err != nil {
		t.Fatal(err)
	}
	f.path(mine, f.env.Bin)
	if p := f.build(); !p.Empty() {
		t.Fatalf("plan %+v", p)
	}
}

// The user's real case: the bin dir is last on PATH, but once the old copies
// are gone every tool resolves to it, so no PATH change is needed.
func TestNoPathStepWhenRemovalsLeaveBinDirFirst(t *testing.T) {
	f := newFixture(t)
	f.managed("kubectl", "1.34.2")
	usr := f.dir("usr/local/bin")
	f.exe(filepath.Join(usr, "kubectl"))
	f.path(usr, f.dir("usr/bin"), f.env.Bin)
	p := f.build()
	if p.PathStep != nil {
		t.Fatalf("unexpected PATH step %+v", p.PathStep)
	}
}

func TestPathStepWhenBinDirMissingFromPath(t *testing.T) {
	f := newFixture(t)
	f.managed("kubectl", "1.34.2")
	f.managed("k9s", "0.50.6")
	usr := f.dir("usr/local/bin")
	f.exe(filepath.Join(usr, "kubectl"))
	f.path(usr)
	got := f.render()
	for _, want := range []string{
		"# 1. Manual installs\n",
		"# 2. Put " + f.env.Bin + " on PATH\n",
		"# " + f.env.Bin + " is not on PATH, so k9s, kubectl would not be found.\n",
		`echo 'export PATH="$HOME/.local/bin:$PATH"' >> ~/.zshrc` + "\n",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q:\n%s", want, got)
		}
	}
}

func TestPathStepOnlyWhenNothingToRemove(t *testing.T) {
	f := newFixture(t)
	f.managed("kubectl", "1.34.2")
	f.path(f.dir("usr/bin"))
	got := f.render()
	if !strings.Contains(got, "# 1. Put "+f.env.Bin+" on PATH\n") {
		t.Fatalf("got:\n%s", got)
	}
	if strings.Contains(got, "remove the old copies") {
		t.Fatalf("header talks about removals:\n%s", got)
	}
	if p := f.build(); p.Empty() || len(p.Copies) != 0 {
		t.Fatalf("plan %+v", p)
	}
}

// A copy the plan does not remove still shadows the managed link.
func TestPathStepNamesWhatStillShadows(t *testing.T) {
	f := newFixture(t)
	f.managed("kubectl", "1.34.2")
	usr := f.dir("usr/bin")
	other := f.exe(filepath.Join(usr, "kubectl"))
	f.path(usr, f.env.Bin)
	p, err := Find(f.env)
	if err != nil {
		t.Fatal(err)
	}
	st := pathStep(f.env, dirsOf(f.env.Path), nil) // nothing removed
	if st == nil || len(st.Elsewhere) != 1 || st.Elsewhere[0] != "kubectl would still resolve to "+other {
		t.Fatalf("step %+v (plan %+v)", st, p)
	}
	if p.PathStep != nil {
		t.Fatalf("plan removes the copy, so no PATH step: %+v", p.PathStep)
	}
}

func TestPathLinePerShell(t *testing.T) {
	cases := []struct{ shell, goos, want string }{
		{"/bin/zsh", "linux", `echo 'export PATH="$HOME/.local/bin:$PATH"' >> ~/.zshrc`},
		{"/bin/bash", "linux", `echo 'export PATH="$HOME/.local/bin:$PATH"' >> ~/.bashrc`},
		{"/bin/bash", "darwin", `echo 'export PATH="$HOME/.local/bin:$PATH"' >> ~/.bash_profile`},
		{"/bin/sh", "linux", `echo 'export PATH="$HOME/.local/bin:$PATH"' >> ~/.profile`},
		{"", "linux", `echo 'export PATH="$HOME/.local/bin:$PATH"' >> ~/.profile`},
		{"/usr/bin/fish", "linux", "fish_add_path -m '{bin}'"},
	}
	for _, c := range cases {
		f := newFixture(t)
		f.managed("kubectl", "1.34.2")
		f.env.Shell, f.env.GOOS = c.shell, c.goos
		f.path(f.dir("usr/bin"))
		want := strings.ReplaceAll(c.want, "{bin}", f.env.Bin)
		if got := f.render(); !strings.Contains(got, want+"\n") {
			t.Fatalf("%s/%s: missing %q:\n%s", c.shell, c.goos, want, got)
		}
	}
}

func TestPathLineOutsideHomeIsLiteral(t *testing.T) {
	f := newFixture(t)
	f.env.Bin = f.dir("opt/bin")
	f.env.Store.P.Bin = f.env.Bin
	f.managed("kubectl", "1.34.2")
	f.path(f.dir("usr/bin"))
	want := `echo 'export PATH="` + f.env.Bin + `:$PATH"' >> ~/.zshrc`
	if got := f.render(); !strings.Contains(got, want) {
		t.Fatalf("missing %q:\n%s", want, got)
	}
}

func TestPathWithSpaceIsQuoted(t *testing.T) {
	f := newFixture(t)
	f.managed("kubectl", "1.34.2")
	odd := f.dir("Applications/My Tools")
	f.exe(filepath.Join(odd, "kubectl"))
	f.path(odd, f.env.Bin)
	got := f.render()
	want := "sudo rm '" + filepath.Join(odd, "kubectl") + "'\n"
	if !strings.Contains(got, want) {
		t.Fatalf("missing %q:\n%s", want, got)
	}
}

func TestSymlinkedPathDirsCountOnce(t *testing.T) {
	f := newFixture(t)
	f.managed("kubectl", "1.34.2")
	usr := f.dir("usr/bin")
	f.exe(filepath.Join(usr, "kubectl"))
	alias := filepath.Join(f.root, "bin")
	if err := os.Symlink(usr, alias); err != nil {
		t.Fatal(err)
	}
	f.path(usr, alias, f.env.Bin)
	p := f.build()
	if len(p.Copies) != 1 {
		t.Fatalf("copies %+v", p.Copies)
	}
}

func TestUnmanagedVersionedLeftoverInBinDir(t *testing.T) {
	f := newFixture(t)
	f.managed("talosctl", "1.12.2")
	old := f.exe(filepath.Join(f.env.Bin, "talosctl-1-11-3"))
	f.path(f.env.Bin)
	got := f.render()
	if !strings.Contains(got, "rm "+old+"\n") || strings.Contains(got, "sudo") {
		t.Fatalf("got:\n%s", got)
	}
}

func TestFindDoesNotProbeOwners(t *testing.T) {
	f := newFixture(t)
	f.managed("kubectl", "1.34.2")
	usr := f.dir("usr/bin")
	f.exe(filepath.Join(usr, "kubectl"))
	f.env.Owner = func(context.Context, string) (Owner, error) {
		t.Fatal("Find probed an owner")
		return Owner{}, nil
	}
	f.path(usr, f.env.Bin)
	p, err := Find(f.env)
	if err != nil || len(p.Copies) != 1 {
		t.Fatalf("plan %+v err %v", p, err)
	}
}
