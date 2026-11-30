package takeover

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/Andr0id88/dittybag/internal/runner"
)

// look finds only the named tools, at /usr/bin/<name>.
func look(have ...string) func(string) (string, error) {
	return func(name string) (string, error) {
		for _, h := range have {
			if h == name {
				return "/usr/bin/" + name, nil
			}
		}
		return "", exec.ErrNotFound
	}
}

var notOwned = runner.Result{Stdout: "file /usr/local/bin/kubectl is not owned by any package\n", Err: &exec.ExitError{}}

func TestRPMOwner(t *testing.T) {
	f := &runner.Fake{Results: map[string]runner.Result{
		`rpm -qf --qf %{NAME}\n /usr/bin/k9s`:           {Stdout: "k9s\n"},
		`rpm -qf --qf %{NAME}\n /usr/local/bin/kubectl`: notOwned,
	}}
	probe := SystemOwner(f, linux, look("rpm", "dnf", "yum"))
	got, err := probe(context.Background(), "/usr/bin/k9s")
	if err != nil || got != (Owner{Remove: "sudo dnf remove", Package: "k9s"}) {
		t.Fatalf("got %+v, %v", got, err)
	}
	got, err = probe(context.Background(), "/usr/local/bin/kubectl")
	if err != nil || got != (Owner{}) {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestRPMWithoutDNFUsesYum(t *testing.T) {
	f := &runner.Fake{Results: map[string]runner.Result{
		`rpm -qf --qf %{NAME}\n /usr/bin/k9s`: {Stdout: "k9s\n"},
	}}
	got, err := SystemOwner(f, linux, look("rpm", "yum"))(context.Background(), "/usr/bin/k9s")
	if err != nil || got.Remove != "sudo yum remove" {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestRPMProbeFailureIsUnknown(t *testing.T) {
	f := &runner.Fake{Results: map[string]runner.Result{
		`rpm -qf --qf %{NAME}\n /usr/bin/k9s`: {Err: context.DeadlineExceeded},
	}}
	if _, err := SystemOwner(f, linux, look("rpm", "dnf"))(context.Background(), "/usr/bin/k9s"); err == nil {
		t.Fatal("want an error")
	}
}

func TestDpkgOwner(t *testing.T) {
	f := &runner.Fake{Results: map[string]runner.Result{
		"dpkg -S /usr/bin/yq":            {Stdout: "diversion by foo from: /usr/bin/yq\nyq:amd64: /usr/bin/yq\n"},
		"dpkg -S /usr/local/bin/kubectl": {Stderr: "dpkg-query: no path found matching pattern /usr/local/bin/kubectl\n", Err: &exec.ExitError{}},
	}}
	probe := SystemOwner(f, linux, look("dpkg"))
	got, err := probe(context.Background(), "/usr/bin/yq")
	if err != nil || got != (Owner{Remove: "sudo apt remove", Package: "yq"}) {
		t.Fatalf("got %+v, %v", got, err)
	}
	got, err = probe(context.Background(), "/usr/local/bin/kubectl")
	if err != nil || got != (Owner{}) {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestBrewOwner(t *testing.T) {
	prefix := t.TempDir()
	real := filepath.Join(prefix, "Cellar", "kubernetes-cli", "1.34.2", "bin", "kubectl")
	if err := os.MkdirAll(filepath.Dir(real), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(real, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(prefix, "bin", "kubectl")
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../Cellar/kubernetes-cli/1.34.2/bin/kubectl", link); err != nil {
		t.Fatal(err)
	}
	stray := filepath.Join(prefix, "bin", "k9s")
	if err := os.WriteFile(stray, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	f := &runner.Fake{Results: map[string]runner.Result{
		"brew --prefix":               {Stdout: prefix + "\n"},
		"dpkg -S /usr/local/bin/helm": {Stderr: "dpkg-query: no path found matching pattern /usr/local/bin/helm\n", Err: &exec.ExitError{}},
	}}
	probe := SystemOwner(f, linux, look("brew", "dpkg"))
	got, err := probe(context.Background(), link)
	if err != nil || got != (Owner{Remove: "brew uninstall", Package: "kubernetes-cli"}) {
		t.Fatalf("got %+v, %v", got, err)
	}
	// Under the prefix but not a formula: unknown, never guessed.
	if _, err := probe(context.Background(), stray); err == nil {
		t.Fatal("want an error for a file brew does not own")
	}
	// Outside the prefix: brew is not asked, the next probe is.
	got, err = probe(context.Background(), "/usr/local/bin/helm")
	if err != nil || got != (Owner{}) {
		t.Fatalf("got %+v, %v", got, err)
	}
	n := 0
	for _, c := range f.Calls {
		if c == "brew --prefix" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("brew --prefix ran %d times: %v", n, f.Calls)
	}
}

var linux = System{GOOS: "linux", Home: "/home/you"}

// Without rpm or dpkg on Linux (Arch, Alpine, NixOS) nobody can say a
// system file is unowned: only /usr/local and $HOME are the user's own.
func TestLinuxWithoutPackageManager(t *testing.T) {
	f := &runner.Fake{}
	probe := SystemOwner(f, linux, look())
	for _, p := range []string{"/usr/local/bin/kubectl", "/home/you/bin/kubectl"} {
		if got, err := probe(context.Background(), p); err != nil || got != (Owner{}) {
			t.Fatalf("%s: got %+v, %v", p, got, err)
		}
	}
	for _, p := range []string{"/usr/bin/kubectl", "/opt/bin/kubectl"} {
		if _, err := probe(context.Background(), p); err == nil {
			t.Fatalf("%s: want unknown owner", p)
		}
	}
	if len(f.Calls) != 0 {
		t.Fatalf("calls %v", f.Calls)
	}
}

func TestMacWithoutPackageManagerMeansUnowned(t *testing.T) {
	got, err := SystemOwner(&runner.Fake{}, System{GOOS: "darwin"}, look())(context.Background(), "/usr/bin/kubectl")
	if err != nil || got != (Owner{}) {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestSnapAndNixAreUnknown(t *testing.T) {
	f := &runner.Fake{}
	probe := SystemOwner(f, linux, look("rpm", "dpkg"))
	for _, p := range []string{"/snap/bin/kubectl", "/nix/store/abc-kubectl/bin/kubectl"} {
		if _, err := probe(context.Background(), p); err == nil {
			t.Fatalf("%s: want unknown owner", p)
		}
	}
	if len(f.Calls) != 0 {
		t.Fatalf("package managers asked about snap or nix paths: %v", f.Calls)
	}
}

func TestProbeErrorsAreUnknown(t *testing.T) {
	f := &runner.Fake{Results: map[string]runner.Result{
		"dpkg -S /x": {Err: errors.New("boom")},
	}}
	if _, err := SystemOwner(f, linux, look("dpkg"))(context.Background(), "/x"); err == nil {
		t.Fatal("want an error")
	}
}

func TestRPMFailureIsUnknownNotUnowned(t *testing.T) {
	f := &runner.Fake{Results: map[string]runner.Result{
		`rpm -qf --qf %{NAME}\n /usr/bin/k9s`: {Stderr: "error: rpmdb open failed\n", Err: &exec.ExitError{}},
	}}
	if _, err := SystemOwner(f, linux, look("rpm", "dnf"))(context.Background(), "/usr/bin/k9s"); err == nil {
		t.Fatal("a failed rpm query must be unknown, not unowned")
	}
}

func TestRPMSeveralOwnersIsUnknown(t *testing.T) {
	f := &runner.Fake{Results: map[string]runner.Result{
		`rpm -qf --qf %{NAME}\n /usr/bin/k9s`: {Stdout: "k9s\nk9s-extra\n"},
		`rpm -qf --qf %{NAME}\n /usr/bin/yq`:  {Stdout: "yq\nyq\n"}, // multilib: one name twice
		`rpm -qf --qf %{NAME}\n /usr/bin/x`:   {Stdout: "\n"},
	}}
	probe := SystemOwner(f, linux, look("rpm", "dnf"))
	if _, err := probe(context.Background(), "/usr/bin/k9s"); err == nil {
		t.Fatal("several owners must be unknown")
	}
	if got, err := probe(context.Background(), "/usr/bin/yq"); err != nil || got.Package != "yq" {
		t.Fatalf("got %+v, %v", got, err)
	}
	if _, err := probe(context.Background(), "/usr/bin/x"); err == nil {
		t.Fatal("empty answer must be unknown")
	}
}

func TestRpmOstreeRemove(t *testing.T) {
	f := &runner.Fake{Results: map[string]runner.Result{
		`rpm -qf --qf %{NAME}\n /usr/bin/k9s`: {Stdout: "k9s\n"},
	}}
	got, err := SystemOwner(f, System{GOOS: "linux", Ostree: true}, look("rpm", "dnf"))(context.Background(), "/usr/bin/k9s")
	if err != nil || got != (Owner{Remove: RpmOstreeRemove, Package: "k9s"}) {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestDpkgFailureAndSeveralOwnersAreUnknown(t *testing.T) {
	f := &runner.Fake{Results: map[string]runner.Result{
		"dpkg -S /usr/bin/a": {Stderr: "dpkg-query: error: database locked\n", Err: &exec.ExitError{}},
		"dpkg -S /usr/bin/b": {Stdout: "pkg-one, pkg-two: /usr/bin/b\n"},
		"dpkg -S /usr/bin/c": {Stdout: "garbage\n"},
	}}
	probe := SystemOwner(f, linux, look("dpkg"))
	for _, p := range []string{"/usr/bin/a", "/usr/bin/b", "/usr/bin/c"} {
		if _, err := probe(context.Background(), p); err == nil {
			t.Fatalf("%s: want unknown", p)
		}
	}
}

func TestBrewPrefixFailureStillTriesRPM(t *testing.T) {
	f := &runner.Fake{Results: map[string]runner.Result{
		"brew --prefix":                                 {Err: errors.New("brew broke")},
		`rpm -qf --qf %{NAME}\n /usr/bin/k9s`:           {Stdout: "k9s\n"},
		`rpm -qf --qf %{NAME}\n /usr/local/bin/kubectl`: notOwned,
	}}
	probe := SystemOwner(f, linux, look("brew", "rpm", "dnf"))
	got, err := probe(context.Background(), "/usr/bin/k9s")
	if err != nil || got.Package != "k9s" {
		t.Fatalf("got %+v, %v", got, err)
	}
	// Not owned by rpm, but brew could not say: unknown, never plain rm.
	if _, err := probe(context.Background(), "/usr/local/bin/kubectl"); err == nil {
		t.Fatal("want unknown when brew could not be asked")
	}
}

func TestBrewCellarOutsidePrefixIsNotBrew(t *testing.T) {
	prefix := t.TempDir()
	other := filepath.Join(t.TempDir(), "Cellar", "fake", "1.0", "bin", "kubectl")
	if err := os.MkdirAll(filepath.Dir(other), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(other, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	f := &runner.Fake{Results: map[string]runner.Result{"brew --prefix": {Stdout: prefix + "\n"}}}
	got, err := SystemOwner(f, System{GOOS: "darwin"}, look("brew"))(context.Background(), other)
	if err != nil || got != (Owner{}) {
		t.Fatalf("got %+v, %v", got, err)
	}
}
