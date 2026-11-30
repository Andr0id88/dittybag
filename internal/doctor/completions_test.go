package doctor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// realZsh lays out the shape of a real zsh setup: ~/.zshrc a symlink to
// $ZDOTDIR/.zshrc, ZDOTDIR exported from ~/.zshenv, completions loaded by
// a helper function, an fpath dir and an antigen bundle, and a sourced file.
func realZsh(e *env) (zdot string) {
	zdot = filepath.Join(e.home, ".config", "zsh")
	e.write(filepath.Join(e.home, ".zshenv"), "export ZDOTDIR=\"$HOME/.config/zsh\"\n", 0o644)
	e.write(filepath.Join(zdot, ".zshrc"), strings.Join([]string{
		"# kubectl completion zsh is cached below",
		"fpath=(~/.config/zsh/completions $fpath)",
		"source $ZDOTDIR/antigen.zsh",
		"antigen bundle git",
		"antigen bundle helm",
		"_load_cached_completion() { local cmd=$1; eval \"$($cmd completion zsh)\"; }",
		"_load_cached_completion kubectl",
		"[ -f ~/.config/zsh/extra.zsh ] && source ~/.config/zsh/extra.zsh",
		"",
	}, "\n"), 0o644)
	e.write(filepath.Join(zdot, "completions", "_talosctl"), "#compdef talosctl\n", 0o644)
	e.write(filepath.Join(zdot, "extra.zsh"), "source <(flux completion zsh)\n", 0o644)
	if err := os.Symlink(filepath.Join(zdot, ".zshrc"), filepath.Join(e.home, ".zshrc")); err != nil {
		e.t.Fatal(err)
	}
	return zdot
}

func TestCompletionsRealZshLayout(t *testing.T) {
	e := newEnv(t, "kubectl", "helm", "talosctl", "flux")
	delete(e.vars, "ZDOTDIR") // as from cron: only ~/.zshenv names it
	realZsh(e)
	c := e.check("completions")
	want(t, c, OK)
	if c.Detail != "zsh completions found for flux, helm, kubectl, talosctl" {
		t.Fatalf("detail %q", c.Detail)
	}
}

func TestCompletionsMissingNamesRealRc(t *testing.T) {
	e := newEnv(t, "kubectl", "k9s", "stern")
	zdot := realZsh(e)
	// $ZDOTDIR/.zshrc is itself a link into a dotfiles repo: the fix names
	// the file zsh reads, not where the link points.
	rc := filepath.Join(zdot, ".zshrc")
	target := filepath.Join(e.home, "dotfiles", "zshrc")
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(rc, target); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, rc); err != nil {
		t.Fatal(err)
	}
	c := e.check("completions")
	want(t, c, WARN)
	if c.Detail != "could not find completions for k9s, stern in your zsh setup" {
		t.Fatalf("detail %q", c.Detail)
	}
	if c.Fix != "add to ~/.config/zsh/.zshrc: source <(k9s completion zsh); source <(stern completion zsh)" {
		t.Fatalf("fix %q", c.Fix)
	}
}

// $SHELL says bash where the login shell is zsh: the zsh setup counts.
func TestCompletionsLoginShellFromPasswd(t *testing.T) {
	e := newEnv(t, "kubectl", "talosctl")
	realZsh(e)
	e.vars["SHELL"] = "/bin/bash"
	e.vars["USER"] = "ada"
	e.write(filepath.Join(e.d.SystemRoot, "etc", "passwd"),
		"root:x:0:0:root:/root:/bin/bash\nada:x:1000:1000:Ada:"+e.home+":/usr/bin/zsh\n", 0o644)
	c := e.check("completions")
	want(t, c, OK)
	if !strings.Contains(c.Detail, "zsh") {
		t.Fatalf("detail %q", c.Detail)
	}
	// Not set up anywhere: the fix is for the login shell.
	e.vars["USER"] = "ada"
	e.write(filepath.Join(e.home, ".config", "zsh", ".zshrc"), "alias k=kubectl\n", 0o644)
	c = e.check("completions")
	want(t, c, WARN)
	if !strings.Contains(c.Fix, "source <(kubectl completion zsh)") {
		t.Fatalf("fix %q", c.Fix)
	}
}

// No usable $SHELL: the login shell, and on macOS zsh.
func TestCompletionsShellFallbacks(t *testing.T) {
	e := newEnv(t, "kubectl")
	delete(e.vars, "SHELL")
	e.vars["USER"] = "ada"
	e.write(filepath.Join(e.d.SystemRoot, "etc", "passwd"), "ada:x:1000:1000::"+e.home+":/bin/bash\n", 0o644)
	e.write(filepath.Join(e.home, ".bashrc"), "source <(kubectl completion bash)\n", 0o644)
	want(t, e.check("completions"), OK)
	e.d.GOOS = "darwin"
	e.write(filepath.Join(e.home, ".zshrc"), "source <(kubectl completion zsh)\n", 0o644)
	if c := e.check("completions"); c.Status != OK || !strings.HasPrefix(c.Detail, "zsh") {
		t.Fatalf("%+v", c)
	}
	// No passwd entry and not macOS: no check, as with an unknown shell.
	e.d.GOOS = "linux"
	e.vars["USER"] = "nobody"
	if e.has("completions") {
		t.Fatal("checked an unknown shell")
	}
}

func TestCompletionsBashFilesAndProfile(t *testing.T) {
	e := newEnv(t, "kubectl", "helm", "talosctl")
	e.vars["SHELL"] = "/bin/bash"
	e.write(filepath.Join(e.home, ".local", "share", "bash-completion", "completions", "kubectl"), "", 0o644)
	e.write(filepath.Join(e.d.SystemRoot, "usr", "share", "bash-completion", "completions", "helm"), "", 0o644)
	e.write(filepath.Join(e.home, ".bash_profile"), ". ~/.bash_extra\n", 0o644)
	e.write(filepath.Join(e.home, ".bash_extra"), "eval \"$(talosctl completion bash)\"\n", 0o644)
	want(t, e.check("completions"), OK)
	if err := os.Remove(filepath.Join(e.home, ".bash_extra")); err != nil {
		t.Fatal(err)
	}
	c := e.check("completions")
	want(t, c, WARN)
	if c.Fix != "add to ~/.bashrc: source <(talosctl completion bash)" {
		t.Fatalf("fix %q", c.Fix)
	}
}

// Plugin managers and compdef name the tool; comments do not count.
func TestCompletionsPluginForms(t *testing.T) {
	for _, line := range []string{
		"plugins=(git kubectl docker)",
		"zinit snippet OMZP::kubectl",
		"zplug \"plugins/kubectl\", from:oh-my-zsh",
		"antigen bundle kubectl",
		"compdef _kubectl kubectl",
	} {
		e := newEnv(t, "kubectl")
		e.write(filepath.Join(e.home, ".zshrc"), line+"\n", 0o644)
		want(t, e.check("completions"), OK)
	}
	e := newEnv(t, "kubectl")
	e.write(filepath.Join(e.home, ".zshrc"), "# source <(kubectl completion zsh)\nalias kubectl-completion=true\n", 0o644)
	want(t, e.check("completions"), WARN)
	e.write(filepath.Join(e.home, ".zshrc"), "plugins=(\n  git\n  kubectl\n)\n", 0o644)
	want(t, e.check("completions"), OK)
	e.write(filepath.Join(e.home, ".oh-my-zsh", "completions", "_kubectl"), "", 0o644)
	e.write(filepath.Join(e.home, ".zshrc"), "\n", 0o644)
	want(t, e.check("completions"), OK)
}

// An unreadable rc file is UNREACHABLE, never a guess.
func TestCompletionsUnreadableRc(t *testing.T) {
	e := newEnv(t, "kubectl")
	if err := os.MkdirAll(filepath.Join(e.home, ".zshrc"), 0o755); err != nil { // a dir: read fails
		t.Fatal(err)
	}
	want(t, e.check("completions"), UNREACHABLE)
}

// Not in /etc/passwd (SSSD, LDAP) and $SHELL says bash: a zsh setup on
// disk is read too, so its completions are not reported missing.
func TestCompletionsZshSetupWithoutPasswdEntry(t *testing.T) {
	e := newEnv(t, "kubectl", "talosctl")
	realZsh(e)
	e.vars["SHELL"] = "/bin/bash"
	e.vars["USER"] = "ldapuser"
	e.write(filepath.Join(e.home, ".bashrc"), "source <(kubectl completion bash)\n", 0o644)
	c := e.check("completions")
	want(t, c, OK)
	if c.Detail != "bash and zsh completions found for kubectl, talosctl" {
		t.Fatalf("detail %q", c.Detail)
	}
}

// A secondary shell whose files cannot be read is skipped when the
// primary shell's were read.
func TestCompletionsSecondaryUnreadable(t *testing.T) {
	e := newEnv(t, "kubectl")
	e.vars["SHELL"] = "/bin/bash"
	e.vars["USER"] = "ada"
	e.write(filepath.Join(e.d.SystemRoot, "etc", "passwd"), "ada:x:1000:1000::"+e.home+":/bin/zsh\n", 0o644)
	e.write(filepath.Join(e.home, ".zshrc"), "source <(kubectl completion zsh)\n", 0o644)
	if err := os.MkdirAll(filepath.Join(e.home, ".bashrc"), 0o755); err != nil {
		t.Fatal(err)
	}
	c := e.check("completions")
	want(t, c, OK)
	if c.Detail != "zsh completions found for kubectl" {
		t.Fatalf("detail %q", c.Detail)
	}
}

// The error names the file once.
func TestCompletionsErrorNamesPathOnce(t *testing.T) {
	e := newEnv(t, "kubectl")
	rc := filepath.Join(e.home, ".zshrc")
	if err := os.MkdirAll(rc, 0o755); err != nil {
		t.Fatal(err)
	}
	c := e.check("completions")
	want(t, c, UNREACHABLE)
	if n := strings.Count(c.Detail, rc); n != 1 {
		t.Fatalf("path %d times in %q", n, c.Detail)
	}
}
