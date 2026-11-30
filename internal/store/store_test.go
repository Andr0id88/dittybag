package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/Andr0id88/dittybag/internal/catalog"
	"github.com/Andr0id88/dittybag/internal/paths"
	"github.com/Andr0id88/dittybag/internal/version"
)

type fakeSource struct {
	failAfter int // fail after writing this many binaries; -1 never
	calls     int
}

func (f *fakeSource) Versions(context.Context, catalog.Tool) ([]version.V, error) { return nil, nil }

func (f *fakeSource) Fetch(_ context.Context, t catalog.Tool, _ version.V, _ catalog.Target, dest string, onProgress func(done, total int64)) error {
	f.calls++
	if onProgress != nil {
		onProgress(10, 10)
	}
	for i, b := range t.Binaries {
		if f.failAfter >= 0 && i >= f.failAfter {
			return errors.New("boom")
		}
		if err := os.WriteFile(filepath.Join(dest, b), []byte("#!/bin/sh\n"), 0o755); err != nil {
			return err
		}
	}
	return nil
}

func newStore(t *testing.T) Store {
	t.Helper()
	h := t.TempDir()
	return Store{P: paths.Paths{
		Home: h, Data: filepath.Join(h, "data"), Cache: filepath.Join(h, "cache"),
		Bin: filepath.Join(h, "bin"),
	}}
}

func mustV(t *testing.T, s string) version.V {
	t.Helper()
	v, err := version.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

var tg = catalog.Target{OS: "linux", Arch: "amd64"}
var talos = catalog.Tool{Name: "talosctl", Binaries: []string{"talosctl"}}

func install(t *testing.T, s Store, tool catalog.Tool, v string) version.V {
	t.Helper()
	vv := mustV(t, v)
	if err := s.Install(context.Background(), &fakeSource{failAfter: -1}, tool, vv, tg, nil); err != nil {
		t.Fatal(err)
	}
	return vv
}

func TestInstallCreatesVersionedLinks(t *testing.T) {
	s := newStore(t)
	v := install(t, s, talos, "1.11.3")
	link := filepath.Join(s.P.Bin, "talosctl-1-11-3")
	dest, err := os.Readlink(link)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(s.P.ToolDir("talosctl", v.String()), "talosctl"); dest != want {
		t.Fatalf("link -> %q, want %q", dest, want)
	}
	if !s.Owned(link) {
		t.Fatal("versioned link not owned")
	}
	// idempotent
	if err := s.Install(context.Background(), &fakeSource{failAfter: -1}, talos, v, tg, nil); err != nil {
		t.Fatal(err)
	}
	got, err := s.Installed("talosctl")
	if err != nil || len(got) != 1 {
		t.Fatalf("Installed = %v, %v", got, err)
	}
}

func TestActivateSwitches(t *testing.T) {
	s := newStore(t)
	a := install(t, s, talos, "1.10.7")
	b := install(t, s, talos, "1.11.3")
	if act, err := s.Active(talos); err != nil || act != nil {
		t.Fatalf("Active before activate = %v, %v", act, err)
	}
	for _, v := range []version.V{a, b, a} {
		if err := s.Activate(talos, v); err != nil {
			t.Fatal(err)
		}
		act, err := s.Active(talos)
		if err != nil || act == nil || *act != v {
			t.Fatalf("Active = %v, %v; want %v", act, err, v)
		}
	}
	if _, err := os.Lstat(filepath.Join(s.P.Bin, "talosctl.dittybag-tmp")); !os.IsNotExist(err) {
		t.Fatal("temp symlink left behind")
	}
	inst, _ := s.Installed("talosctl")
	if !reflect.DeepEqual(inst, []version.V{b, a}) {
		t.Fatalf("Installed = %v", inst)
	}
	if err := s.Activate(talos, mustV(t, "9.9.9")); err == nil {
		t.Fatal("activating a missing version should fail")
	}
}

func TestInstallFailureLeavesNoDir(t *testing.T) {
	s := newStore(t)
	two := catalog.Tool{Name: "two", Binaries: []string{"one", "two"}}
	good := install(t, s, talos, "1.10.7")
	if err := s.Activate(talos, good); err != nil {
		t.Fatal(err)
	}
	v := mustV(t, "2.0.0")
	if err := s.Install(context.Background(), &fakeSource{failAfter: 1}, two, v, tg, nil); err == nil {
		t.Fatal("expected error")
	}
	if _, err := os.Stat(s.P.ToolDir("two", v.String())); !os.IsNotExist(err) {
		t.Fatalf("ToolDir exists after failed install: %v", err)
	}
	if ents, _ := os.ReadDir(filepath.Join(s.P.Cache, "tmp")); len(ents) != 0 {
		t.Fatalf("temp dir not cleaned: %v", ents)
	}
	if inst, _ := s.Installed("two"); len(inst) != 0 {
		t.Fatalf("Installed = %v", inst)
	}
	if act, _ := s.Active(talos); act == nil || *act != good {
		t.Fatalf("previous active changed: %v", act)
	}
}

func TestOwnedRejectsUserSymlink(t *testing.T) {
	s := newStore(t)
	kubectl := catalog.Tool{Name: "kubectl", Binaries: []string{"kubectl"}}
	if err := os.MkdirAll(s.P.Bin, 0o755); err != nil {
		t.Fatal(err)
	}
	foreign := filepath.Join(s.P.Home, "usr-bin-kubectl")
	if err := os.WriteFile(foreign, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(s.P.Bin, "kubectl")
	if err := os.Symlink(foreign, link); err != nil {
		t.Fatal(err)
	}
	if s.Owned(link) {
		t.Fatal("user symlink reported as owned")
	}
	if got := s.Conflicts(kubectl); !reflect.DeepEqual(got, []string{link}) {
		t.Fatalf("Conflicts = %v", got)
	}
	v := install(t, s, kubectl, "1.34.2")
	if err := s.Activate(kubectl, v); !errors.Is(err, ErrUnmanaged) {
		t.Fatalf("Activate err = %v, want ErrUnmanaged", err)
	}
	if d, _ := os.Readlink(link); d != foreign {
		t.Fatalf("user symlink was modified: %q", d)
	}
}

func TestOwnedDanglingAndRelative(t *testing.T) {
	s := newStore(t)
	v := install(t, s, talos, "1.11.3")
	if err := s.Activate(talos, v); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(s.P.ToolDir("talosctl", v.String())); err != nil {
		t.Fatal(err)
	}
	if !s.Owned(filepath.Join(s.P.Bin, "talosctl")) {
		t.Fatal("dangling owned link should still be owned")
	}
	rel := filepath.Join(s.P.Bin, "rel")
	r, _ := filepath.Rel(s.P.Bin, filepath.Join(s.P.Data, "tools", "x", "1.0.0", "x"))
	if err := os.Symlink(r, rel); err != nil {
		t.Fatal(err)
	}
	if !s.Owned(rel) {
		t.Fatal("relative owned link not recognised")
	}
	if s.Owned(filepath.Join(s.P.Bin, "missing")) {
		t.Fatal("missing path owned")
	}
}

func TestOwnedWhenDataIsSymlink(t *testing.T) {
	s := newStore(t)
	real := filepath.Join(s.P.Home, "real")
	if err := os.MkdirAll(real, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, s.P.Data); err != nil {
		t.Fatal(err)
	}
	v := install(t, s, talos, "1.11.3")
	if err := s.Activate(talos, v); err != nil {
		t.Fatal(err)
	}
	if !s.Owned(filepath.Join(s.P.Bin, "talosctl")) {
		t.Fatal("not owned with symlinked Data")
	}
	// link written with the resolved path must count too
	l := filepath.Join(s.P.Bin, "resolved")
	if err := os.Symlink(filepath.Join(real, "tools", "talosctl", "1.11.3", "talosctl"), l); err != nil {
		t.Fatal(err)
	}
	if !s.Owned(l) {
		t.Fatal("resolved-path link not owned")
	}
}

// macOS: t.TempDir and $TMPDIR live under /var, a symlink to /private/var.
// A link target that resolved Data but kept the /var prefix (or the reverse)
// is still inside the tools dir; anything physically outside stays foreign.
func TestOwnedUnderSymlinkedParent(t *testing.T) {
	base := t.TempDir()
	if err := os.MkdirAll(filepath.Join(base, "private", "var"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(base, "private", "var"), filepath.Join(base, "var")); err != nil {
		t.Fatal(err)
	}
	h := filepath.Join(base, "var", "h") // like /var/folders/.../T/TestX/001
	real := filepath.Join(h, "real")
	if err := os.MkdirAll(real, 0o755); err != nil {
		t.Fatal(err)
	}
	s := Store{P: paths.Paths{Home: h, Data: filepath.Join(h, "data"), Cache: filepath.Join(h, "cache"), Bin: filepath.Join(h, "bin")}}
	if err := os.Symlink(real, s.P.Data); err != nil {
		t.Fatal(err)
	}
	v := install(t, s, talos, "1.11.3")
	physReal := filepath.Join(base, "private", "var", "h", "real")
	foreignDir := filepath.Join(h, "elsewhere")
	if err := os.MkdirAll(foreignDir, 0o755); err != nil {
		t.Fatal(err)
	}
	foreignLink := filepath.Join(foreignDir, "talosctl") // a foreign symlink file pointing into tools
	if err := os.Symlink(filepath.Join(real, "tools", "talosctl", "1.11.3", "talosctl"), foreignLink); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, target string
		owned        bool
	}{
		{"data-resolved, /var kept", filepath.Join(real, "tools", "talosctl", "1.11.3", "talosctl"), true},
		{"fully resolved", filepath.Join(physReal, "tools", "talosctl", "1.11.3", "talosctl"), true},
		{"unresolved via data", filepath.Join(s.P.Data, "tools", "talosctl", "1.11.3", "talosctl"), true},
		{"sibling of tools", filepath.Join(real, "toolsx", "talosctl"), false},
		{"outside data", filepath.Join(foreignDir, "x"), false},
		{"through a foreign symlink file", foreignLink, false},
		{"dotdot escape", filepath.Join(real, "tools") + "/../elsewhere/x", false},
	} {
		l := filepath.Join(s.P.Bin, "talosctl")
		_ = os.Remove(l)
		if err := os.Symlink(c.target, l); err != nil {
			t.Fatal(err)
		}
		if got := s.Owned(l); got != c.owned {
			t.Errorf("%s: Owned = %v, want %v", c.name, got, c.owned)
		}
		if !c.owned {
			continue
		}
		act, err := s.Active(talos)
		if err != nil || act == nil || act.String() != v.String() {
			t.Errorf("%s: Active = %v, %v", c.name, act, err)
		}
	}
}

func TestMoveAside(t *testing.T) {
	s := newStore(t)
	if err := os.MkdirAll(s.P.Bin, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(s.P.Bin, "kubectl")
	if err := os.WriteFile(p, []byte("orig"), 0o755); err != nil {
		t.Fatal(err)
	}
	got, err := s.MoveAside(p)
	if err != nil || got != p+".pre-dittybag" {
		t.Fatalf("MoveAside = %q, %v", got, err)
	}
	if b, _ := os.ReadFile(got); string(b) != "orig" {
		t.Fatal("content lost")
	}
	if _, err := os.Lstat(p); !os.IsNotExist(err) {
		t.Fatal("original still there")
	}
	if err := os.WriteFile(p, []byte("second"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := s.MoveAside(p); err == nil {
		t.Fatal("expected error when .pre-dittybag exists")
	}
	if b, _ := os.ReadFile(got); string(b) != "orig" {
		t.Fatal("existing backup was overwritten")
	}
}

func TestRemoveRefusesActive(t *testing.T) {
	s := newStore(t)
	a := install(t, s, talos, "1.10.7")
	b := install(t, s, talos, "1.11.3")
	if err := s.Activate(talos, b); err != nil {
		t.Fatal(err)
	}
	if err := s.Remove(talos, b); !errors.Is(err, ErrActive) {
		t.Fatalf("err = %v, want ErrActive", err)
	}
	if err := s.Remove(talos, a); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(s.P.ToolDir("talosctl", "1.10.7")); !os.IsNotExist(err) {
		t.Fatal("version dir remains")
	}
	if _, err := os.Lstat(filepath.Join(s.P.Bin, "talosctl-1-10-7")); !os.IsNotExist(err) {
		t.Fatal("versioned link remains")
	}
	if _, err := os.Lstat(filepath.Join(s.P.Bin, "talosctl-1-11-3")); err != nil {
		t.Fatal("other version's link removed")
	}
}

func TestInstalledIgnoresJunk(t *testing.T) {
	s := newStore(t)
	install(t, s, talos, "1.11.3")
	base := filepath.Join(s.P.Data, "tools", "talosctl")
	for _, d := range []string{"1.12.0.partial-abc", "junk", "1.9.0-beta.1"} {
		if err := os.MkdirAll(filepath.Join(base, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.Installed("talosctl")
	if err != nil {
		t.Fatal(err)
	}
	want := []version.V{mustV(t, "1.11.3"), mustV(t, "1.9.0-beta.1")}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Installed = %v, want %v", got, want)
	}
	if got, err := s.Installed("none"); err != nil || len(got) != 0 {
		t.Fatalf("missing tool: %v, %v", got, err)
	}
}

func TestCopyTreeFallback(t *testing.T) {
	s := newStore(t)
	src := filepath.Join(s.P.Home, "stage")
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "b"), []byte("hi"), 0o755); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(s.P.Data, "tools", "x", "1.0.0")
	if err := installByCopy(src, dest); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(filepath.Join(dest, "b"))
	if err != nil || fi.Mode().Perm() != 0o755 {
		t.Fatalf("copied file: %v %v", fi, err)
	}
	ents, _ := os.ReadDir(filepath.Dir(dest))
	if len(ents) != 1 {
		t.Fatalf("partial left behind: %v", ents)
	}
}

func TestCleanupCandidates(t *testing.T) {
	vs := func(ss ...string) []version.V {
		var o []version.V
		for _, s := range ss {
			o = append(o, mustV(t, s))
		}
		return o
	}
	inst := vs("1.10.7", "1.12.0", "1.11.2", "1.11.3")
	act := mustV(t, "1.11.3")
	pin := mustV(t, "1.10.7")
	if got := CleanupCandidates(inst, &act, nil); !reflect.DeepEqual(got, vs("1.12.0", "1.10.7")) {
		t.Fatalf("no pin: %v", got)
	}
	if got := CleanupCandidates(inst, &act, &pin); !reflect.DeepEqual(got, vs("1.12.0")) {
		t.Fatalf("pin: %v", got)
	}
	if got := CleanupCandidates(inst, nil, nil); len(got) != 0 {
		t.Fatalf("nil active: %v", got)
	}
}

func TestDeactivateThenRemoveActive(t *testing.T) {
	s := newStore(t)
	b := install(t, s, talos, "1.11.3")
	if err := s.Activate(talos, b); err != nil {
		t.Fatal(err)
	}
	if err := s.Deactivate(talos); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(s.P.Bin, "talosctl")); !os.IsNotExist(err) {
		t.Fatal("active link remains")
	}
	if err := s.Remove(talos, b); err != nil {
		t.Fatal(err)
	}
}

func TestDeactivateRefusesUnmanaged(t *testing.T) {
	s := newStore(t)
	if err := os.MkdirAll(s.P.Bin, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(s.P.Bin, "talosctl")
	if err := os.WriteFile(p, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := s.Deactivate(talos); !errors.Is(err, ErrUnmanaged) {
		t.Fatalf("err = %v, want ErrUnmanaged", err)
	}
	if _, err := os.Lstat(p); err != nil {
		t.Fatal("unmanaged file was touched")
	}
}

func TestDeactivateMissingIsNoop(t *testing.T) {
	s := newStore(t)
	if err := s.Deactivate(talos); err != nil {
		t.Fatal(err)
	}
}

func TestRemoveLastVersionDropsToolDir(t *testing.T) {
	s := newStore(t)
	a := install(t, s, talos, "1.10.7")
	b := install(t, s, talos, "1.11.3")
	toolDir := filepath.Dir(s.P.ToolDir("talosctl", "1.10.7"))
	if err := s.Remove(talos, a); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(toolDir); err != nil {
		t.Fatalf("tool dir gone with a version left: %v", err)
	}
	if err := s.Remove(talos, b); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(toolDir); !os.IsNotExist(err) {
		t.Fatalf("empty tool dir remains: %v", err)
	}
}

// A versioned name left by an old update-talosctl habit blocks Install until
// it is moved aside; owned versioned links are not conflicts.
func TestVersionedConflicts(t *testing.T) {
	s := newStore(t)
	if err := os.MkdirAll(s.P.Bin, 0o755); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(s.P.Bin, "talosctl-1-11-3")
	if err := os.WriteFile(old, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.P.Bin, "talosctl-other"), []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	want := map[string][]string{"1-11-3": {old}}
	if got := s.VersionedConflicts(talos); !reflect.DeepEqual(got, want) {
		t.Fatalf("VersionedConflicts = %v, want %v", got, want)
	}
	if err := s.Install(context.Background(), &fakeSource{failAfter: -1}, talos, mustV(t, "1.11.3"), tg, nil); !errors.Is(err, ErrUnmanaged) {
		t.Fatalf("Install err = %v, want ErrUnmanaged", err)
	}
	if _, err := s.MoveAside(old); err != nil {
		t.Fatal(err)
	}
	install(t, s, talos, "1.11.3")
	install(t, s, talos, "1.12.0-beta.1")
	if got := s.VersionedConflicts(talos); len(got) != 0 {
		t.Fatalf("owned links reported: %v", got)
	}
}

func TestManagedFollowsLinksToManagedLinks(t *testing.T) {
	s := newStore(t)
	v := install(t, s, talos, "1.11.3")
	if err := s.Activate(talos, v); err != nil {
		t.Fatal(err)
	}
	managed := filepath.Join(s.P.Bin, "talosctl")
	userLink := filepath.Join(s.P.Home, "other", "talosctl")
	if err := os.MkdirAll(filepath.Dir(userLink), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(managed, userLink); err != nil {
		t.Fatal(err)
	}
	foreign := filepath.Join(s.P.Home, "other", "kubectl")
	if err := os.WriteFile(foreign, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if !s.Managed(managed) || !s.Managed(userLink) {
		t.Fatalf("Managed: bin link %v, user link %v", s.Managed(managed), s.Managed(userLink))
	}
	if s.Owned(userLink) {
		t.Fatal("a user's link to a managed link is not owned")
	}
	if s.Managed(foreign) || s.Managed(filepath.Join(s.P.Home, "missing")) {
		t.Fatal("foreign or missing file reported as managed")
	}
}

func TestIsVersioned(t *testing.T) {
	for name, want := range map[string]bool{
		"talosctl-1-11-3":              true,
		"talosctl-1-12-0-beta-1":       true,
		"talosctl-1-11-3.pre-dittybag": false,
		"talosctl-1-11":                false,
		"talosctl":                     false,
		"kubectl-1-34-2":               false,
	} {
		if got := IsVersioned("talosctl", name); got != want {
			t.Errorf("IsVersioned(talosctl, %q) = %v, want %v", name, got, want)
		}
	}
}

func TestDownloadStagesVersionDirWithoutLinks(t *testing.T) {
	s := newStore(t)
	src := &fakeSource{failAfter: -1}
	v := mustV(t, "1.11.3")
	var got [2]int64
	if err := s.Download(context.Background(), src, talos, v, tg, func(d, tot int64) { got = [2]int64{d, tot} }); err != nil {
		t.Fatal(err)
	}
	if got != [2]int64{10, 10} {
		t.Fatalf("progress = %v", got)
	}
	if _, err := os.Stat(filepath.Join(s.P.ToolDir("talosctl", v.String()), "talosctl")); err != nil {
		t.Fatalf("version dir not in place: %v", err)
	}
	link := filepath.Join(s.P.Bin, "talosctl-1-11-3")
	if _, err := os.Lstat(link); !os.IsNotExist(err) {
		t.Fatalf("Download must not touch the bin dir: %v", err)
	}
	// Downloading again is a no-op; Install then only links.
	if err := s.Download(context.Background(), src, talos, v, tg, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.Install(context.Background(), src, talos, v, tg, nil); err != nil {
		t.Fatal(err)
	}
	if src.calls != 1 {
		t.Fatalf("fetched %d times, want 1", src.calls)
	}
	if !s.Owned(link) {
		t.Fatal("Install did not create the versioned link")
	}
}

func TestInstallReportsProgress(t *testing.T) {
	s := newStore(t)
	calls := 0
	if err := s.Install(context.Background(), &fakeSource{failAfter: -1}, talos, mustV(t, "1.11.3"), tg, func(int64, int64) { calls++ }); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("progress calls = %d, want 1", calls)
	}
}

func TestHasVersion(t *testing.T) {
	s := newStore(t)
	v := mustV(t, "1.11.3")
	if have, err := s.HasVersion(talos, v); err != nil || have {
		t.Fatalf("before install: %v, %v", have, err)
	}
	install(t, s, talos, "1.11.3")
	if have, err := s.HasVersion(talos, v); err != nil || !have {
		t.Fatalf("after install: %v, %v", have, err)
	}
}
