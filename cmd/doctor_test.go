package cmd

import (
	"bytes"
	"strings"
	"testing"

	"github.com/Andr0id88/kgear/internal/doctor"
)

var sample = []doctor.Check{
	{Name: "path-bin", Status: doctor.OK, Detail: "fine"},
	{Name: "cron", Status: doctor.FAIL, Detail: "dead", Fix: "run kgear cron install"},
	{Name: "kube-skew", Status: doctor.UNREACHABLE, Detail: "timeout"},
}

func TestRenderChecksAlignedPlain(t *testing.T) {
	var b bytes.Buffer
	renderChecks(&b, sample, false)
	want := "OK           path-bin   fine\n" +
		"FAIL         cron       dead\n" +
		"  fix: run kgear cron install\n" +
		"UNREACHABLE  kube-skew  timeout\n"
	if b.String() != want {
		t.Fatalf("got:\n%q\nwant:\n%q", b.String(), want)
	}
	if strings.Contains(b.String(), "\x1b") {
		t.Fatal("no colour expected")
	}
}

func TestRenderChecksColour(t *testing.T) {
	var b bytes.Buffer
	renderChecks(&b, sample, true)
	if !strings.Contains(b.String(), "\x1b[31mFAIL\x1b[0m") {
		t.Fatalf("got %q", b.String())
	}
}

func TestRenderChecksMultilineAndTabDetail(t *testing.T) {
	checks := []doctor.Check{
		{Name: "a", Status: doctor.UNREACHABLE, Detail: "kubectl: exit 1:\nline two\n\tindented", Fix: "do\nthis"},
		{Name: "b", Status: doctor.OK, Detail: "fine"},
	}
	var b bytes.Buffer
	renderChecks(&b, checks, false)
	want := "UNREACHABLE  a  kubectl: exit 1: line two indented\n" +
		"  fix: do this\n" +
		"OK           b  fine\n"
	if b.String() != want {
		t.Fatalf("got %q want %q", b.String(), want)
	}
}

// Colour only on a terminal, and never when NO_COLOR is set to anything.
func TestWantColour(t *testing.T) {
	env := func(v string) func(string) string {
		return func(k string) string {
			if k == "NO_COLOR" {
				return v
			}
			return ""
		}
	}
	for _, c := range []struct {
		tty     bool
		noColor string
		want    bool
	}{
		{true, "", true},
		{true, "1", false},
		{true, "0", false},
		{false, "", false},
		{false, "1", false},
	} {
		if got := wantColour(env(c.noColor), c.tty); got != c.want {
			t.Errorf("tty %v NO_COLOR %q: colour %v, want %v", c.tty, c.noColor, got, c.want)
		}
	}
}
