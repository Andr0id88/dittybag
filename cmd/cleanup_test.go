package cmd

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Andr0id88/kgear/internal/apply"
	"github.com/Andr0id88/kgear/internal/runner"
)

// cleanupDeps has k9s active at 0.50.7 with 0.50.6, 0.50.5 and 0.50.4
// installed: 0.50.6 is kept for rollback, 0.50.5 and 0.50.4 are candidates.
func cleanupDeps(t *testing.T, cfg string) *Deps {
	t.Helper()
	src := &fakeSrc{}
	d := testDeps(t, cfg, src)
	for _, v := range []string{"0.50.4", "0.50.5", "0.50.6", "0.50.7"} {
		install(t, d, src, "k9s", v)
	}
	return d
}

func runClean(d *Deps, dry, yes, tty bool, stdin string) (int, string, string) {
	var o, e bytes.Buffer
	code := runCleanup(context.Background(), d, dry, yes, tty, strings.NewReader(stdin), &o, &e)
	return code, o.String(), e.String()
}

func installedCount(t *testing.T, d *Deps) int {
	t.Helper()
	tool, _ := d.Catalog.Get("k9s")
	vs, err := d.Store.Installed(tool.Name)
	if err != nil {
		t.Fatal(err)
	}
	return len(vs)
}

func TestCleanupDryRunRemovesNothing(t *testing.T) {
	d := cleanupDeps(t, k9sLatest)
	code, out, errOut := runClean(d, true, false, false, "")
	if code != 0 || errOut != "" {
		t.Fatalf("code=%d err=%q", code, errOut)
	}
	if !strings.Contains(out, "k9s 0.50.5") || !strings.Contains(out, "k9s 0.50.4") || strings.Contains(out, "0.50.6") {
		t.Fatalf("out=%q", out)
	}
	if n := installedCount(t, d); n != 4 {
		t.Fatalf("installed %d", n)
	}
}

func TestCleanupNonTTYWithoutYesRefuses(t *testing.T) {
	d := cleanupDeps(t, k9sLatest)
	code, _, errOut := runClean(d, false, false, false, "y\n")
	if code != 1 || !strings.Contains(errOut, "--yes") {
		t.Fatalf("code=%d err=%q", code, errOut)
	}
	if n := installedCount(t, d); n != 4 {
		t.Fatalf("installed %d", n)
	}
}

func TestCleanupYesRemoves(t *testing.T) {
	d := cleanupDeps(t, k9sLatest)
	code, out, errOut := runClean(d, false, true, false, "")
	if code != 0 || errOut != "" || !strings.Contains(out, "removed k9s 0.50.5") {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	if n := installedCount(t, d); n != 2 {
		t.Fatalf("installed %d", n)
	}
}

func TestCleanupPromptAnswers(t *testing.T) {
	d := cleanupDeps(t, k9sLatest)
	if code, out, _ := runClean(d, false, false, true, "n\n"); code != 0 || !strings.Contains(out, "Remove 2 versions? [y/N]") || installedCount(t, d) != 4 {
		t.Fatalf("no: code=%d out=%q", code, out)
	}
	if code, _, _ := runClean(d, false, false, true, "y\n"); code != 0 || installedCount(t, d) != 2 {
		t.Fatalf("yes: code=%d n=%d", code, installedCount(t, d))
	}
}

func TestCleanupKeepsPinned(t *testing.T) {
	// An old version pinned in config is kept even though it is neither
	// active nor the newest older one.
	d := cleanupDeps(t, "version: 1\nclis:\n  k9s: {pin: 0.50.4}\n")
	code, out, _ := runClean(d, true, false, false, "")
	if code != 0 || strings.Contains(out, "0.50.4") || !strings.Contains(out, "k9s 0.50.5") {
		t.Fatalf("code=%d out=%q", code, out)
	}
}

func TestCleanupLockHeldExits3(t *testing.T) {
	d := cleanupDeps(t, k9sLatest)
	unlock, err := apply.Lock(d.Paths)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	code, _, errOut := runClean(d, false, true, false, "")
	if code != 3 || errOut != "kgear: another kgear is running\n" {
		t.Fatalf("code=%d err=%q", code, errOut)
	}
	if n := installedCount(t, d); n != 4 {
		t.Fatalf("installed %d", n)
	}
}

func TestCleanupConfigErrorExits2(t *testing.T) {
	d := &Deps{CfgErr: errors.New("bad")}
	d.Paths.State = t.TempDir()
	if code, _, _ := runClean(d, false, true, false, ""); code != 2 {
		t.Fatalf("code=%d", code)
	}
}

const tabFixture = "# c\n0 1 * * * x\n"

func cronFake(tab string) *runner.Fake {
	return &runner.Fake{Results: map[string]runner.Result{"crontab -l": {Stdout: tab}, "crontab -": {}}}
}

func runCronInst(r runner.StdinRunner, bin string, yes, tty bool, stdin string) (int, string, string) {
	var o, e bytes.Buffer
	code := runCronInstall(context.Background(), r, bin, yes, tty, strings.NewReader(stdin), &o, &e)
	return code, o.String(), e.String()
}

func TestCronInstallCommand(t *testing.T) {
	bin := "/opt/kgear/kgear"
	f := cronFake(tabFixture)
	code, _, errOut := runCronInst(f, bin, false, false, "y\n")
	if code != 1 || !strings.Contains(errOut, "--yes") || len(f.Stdin) != 0 {
		t.Fatalf("non-tty: code=%d err=%q", code, errOut)
	}
	code, out, _ := runCronInst(f, bin, false, true, "n\n")
	if code != 0 || len(f.Stdin) != 0 || !strings.Contains(out, "add:     10 11 * * 1-5 /opt/kgear/kgear sync # kgear") {
		t.Fatalf("decline: code=%d out=%q", code, out)
	}
	code, _, _ = runCronInst(f, bin, true, false, "")
	if code != 0 || string(f.Stdin["crontab -"]) != tabFixture+"10 11 * * 1-5 /opt/kgear/kgear sync # kgear\n" {
		t.Fatalf("yes: code=%d wrote %q", code, f.Stdin["crontab -"])
	}
}

func TestCronInstallRefusesEphemeralBin(t *testing.T) {
	for _, bin := range []string{
		"/home/u/.cache/go-build/ab/cd/kgear",
		"/tmp/go-build123/b001/exe/kgear",
		os.TempDir() + "/x/kgear",
	} {
		f := cronFake(tabFixture)
		code, _, errOut := runCronInst(f, bin, true, false, "")
		if code != 1 || !strings.Contains(errOut, "temporary build") || len(f.Calls) != 0 {
			t.Errorf("%s: code=%d err=%q calls=%v", bin, code, errOut, f.Calls)
		}
	}
}

// macOS: TMPDIR is /var/folders/.../T/ (trailing slash) and /var is a
// symlink to /private/var; either spelling of a temp binary is refused.
func TestEphemeralBinSymlinkedTMPDIR(t *testing.T) {
	// Resolve the test dir itself (it is under /var on macOS) so phys is
	// fully resolved, as os.Executable plus EvalSymlinks would give.
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	phys := filepath.Join(base, "private", "var", "T")
	if err := os.MkdirAll(phys, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(base, "private", "var"), filepath.Join(base, "var")); err != nil {
		t.Fatal(err)
	}
	tmp := filepath.Join(base, "var", "T") + "/"
	t.Setenv("TMPDIR", tmp)
	for bin, want := range map[string]bool{
		os.TempDir() + "/x/kgear":                      true, // .../T//x/kgear, as in the macOS CI log
		filepath.Join(tmp, "x", "kgear"):               true,
		filepath.Join(phys, "x", "kgear"):              true, // what os.Executable+EvalSymlinks yields
		filepath.Join(base, "var", "Tx", "kgear"):      false,
		filepath.Join(base, "private", "var", "kgear"): false,
	} {
		if got := ephemeralBin(bin); got != want {
			t.Errorf("ephemeralBin(%q) = %v, want %v", bin, got, want)
		}
	}
}

func TestCronRemoveCommand(t *testing.T) {
	f := cronFake(tabFixture + "10 11 * * 1-5 /b sync # kgear\n")
	var o, e bytes.Buffer
	if code := runCronRemove(context.Background(), f, &o, &e); code != 0 || string(f.Stdin["crontab -"]) != tabFixture {
		t.Fatalf("code=%d wrote %q", code, f.Stdin["crontab -"])
	}
}

func TestCleanupUnreadableToolsDirFails(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root ignores directory modes")
	}
	d := cleanupDeps(t, k9sLatest)
	tools := d.Paths.Data + "/tools"
	if err := os.Chmod(tools, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(tools, 0o755); err != nil {
			t.Error(err)
		}
	})
	code, out, errOut := runClean(d, false, true, false, "")
	if code != 1 || errOut == "" || strings.Contains(out, "removed") {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	if err := os.Chmod(tools, 0o755); err != nil {
		t.Fatal(err)
	}
	if n := installedCount(t, d); n != 4 {
		t.Fatalf("installed %d", n)
	}
}

func TestCleanupInterrupted(t *testing.T) {
	d := cleanupDeps(t, k9sLatest)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var o, e bytes.Buffer
	code := runCleanup(ctx, d, false, true, false, strings.NewReader(""), &o, &e)
	if code != 1 || !strings.Contains(e.String(), "cleanup interrupted after 0 of 2") || installedCount(t, d) != 4 {
		t.Fatalf("code=%d err=%q", code, e.String())
	}
}

// /dev/null is a character device but no terminal: confirmation prompts
// must not treat `kgear remove x </dev/null` as interactive.
func TestDevNullIsNotATerminal(t *testing.T) {
	f, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if fileIsTerminal(f) {
		t.Error("/dev/null counted as a terminal")
	}
}

func TestVersionCountWording(t *testing.T) {
	for n, want := range map[int]string{1: "1 version", 2: "2 versions", 12: "12 versions"} {
		if got := versionCount(n); got != want {
			t.Errorf("versionCount(%d) = %q, want %q", n, got, want)
		}
	}
}
