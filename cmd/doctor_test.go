package cmd

import (
	"bytes"
	"strings"
	"testing"

	"github.com/Andr0id88/dittybag/internal/doctor"
)

var sample = []doctor.Check{
	{Name: "path-bin", Status: doctor.OK, Detail: "fine"},
	{Name: "cron", Status: doctor.FAIL, Detail: "dead", Fix: "run dittybag cron install"},
	{Name: "kube-skew", Status: doctor.UNREACHABLE, Detail: "timeout"},
}

func TestRenderChecksAlignedPlain(t *testing.T) {
	var b bytes.Buffer
	renderChecks(&b, sample, false)
	want := "OK           path-bin   fine\n" +
		"FAIL         cron       dead\n" +
		"  fix: run dittybag cron install\n" +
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
