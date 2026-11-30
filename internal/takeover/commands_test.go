package takeover

import (
	"strings"
	"testing"
)

func TestCommandBlockExcludesUnknownOwnersAndProse(t *testing.T) {
	p := Plan{Bin: "/home/you/.local/bin", Home: "/home/you", Shell: "/bin/zsh", Copies: []Copy{
		{Path: "/usr/local/bin/kubectl", Shadowing: true},
		{Path: "/opt/mystery/helm", Unknown: true, Shadowing: true},
		{Path: "/usr/bin/k9s", Bin: "k9s", Shadowing: true, Owner: Owner{Remove: "sudo dnf remove", Package: "k9s"}},
	}}
	b := RenderBlock(p)
	if b.Commands != "sudo rm /usr/local/bin/kubectl\nsudo dnf remove k9s\n" {
		t.Fatalf("commands: %q", b.Commands)
	}
	if !strings.Contains(b.Text, "# sudo rm /opt/mystery/helm") {
		t.Fatal("unknown owner explanation lost")
	}
	if got := RenderBlock(Plan{Bin: p.Bin}).Commands; got != "" {
		t.Fatalf("no-op copied: %q", got)
	}
	p.Copies = p.Copies[1:2]
	if got := RenderBlock(p).Commands; got != "" {
		t.Fatalf("unknown owner copied: %q", got)
	}
}

func TestCommandBlockPreservesShellContinuations(t *testing.T) {
	p := Plan{Copies: []Copy{
		{Path: "/usr/local/" + strings.Repeat("long/", 10) + "kubectl", Shadowing: true},
		{Path: "/opt/My Tools/helm", Shadowing: true},
	}}
	b := RenderBlock(p)
	want := "sudo rm /usr/local/" + strings.Repeat("long/", 10) + "kubectl \\\n        '/opt/My Tools/helm'\n"
	if b.Commands != want {
		t.Fatalf("commands: %q; want %q", b.Commands, want)
	}
}
