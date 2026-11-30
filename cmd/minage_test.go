package cmd

import (
	"strings"
	"testing"
	"time"
)

var syncClock = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

func daysBefore(n float64) time.Time {
	return syncClock.Add(-time.Duration(n * 24 * float64(time.Hour)))
}

// sync holds a young release back, takes one old enough, says so once
// per release, and still exits 0.
func TestSyncMinAge(t *testing.T) {
	src := &fakeSrc{
		versions: map[string][]string{"k9s": {"0.50.5", "0.50.6", "0.50.7"}, "stern": {"1.30.0"}, "yq": {"4.45.0"}},
		released: map[string]map[string]time.Time{
			"k9s":   {"0.50.5": daysBefore(30), "0.50.6": daysBefore(4), "0.50.7": daysBefore(1)},
			"stern": {"1.30.0": daysBefore(0.5)},
		},
	}
	cfg := "version: 1\nminAge: 3d\nclis:\n  k9s: {track: latest}\n  stern: {track: latest}\n  yq: {track: latest}\n"
	d := testDeps(t, cfg, src)
	d.Now = func() time.Time { return syncClock }
	install(t, d, src, "k9s", "0.50.5")
	code, out, errOut := run(t, d)
	want := "upgraded k9s 0.50.5 -> 0.50.6\n" + // old enough
		"installed yq 4.45.0\n" + // no date known: old enough
		"k9s 0.50.7 held back by minAge: 2 more days\n" +
		"stern 1.30.0 held back by minAge: 3 more days\n" // first install waits too
	if code != 0 || errOut != "" || out != want {
		t.Fatalf("code %d\nstdout:\n%s\nstderr:\n%s", code, out, errOut)
	}
	// A day later: still held, not said again.
	d.Now = func() time.Time { return syncClock.Add(24 * time.Hour) }
	if code, out, errOut := run(t, d); code != 0 || out != "" || errOut != "" {
		t.Fatalf("second run: code %d out %q err %q", code, out, errOut)
	}
	// Old enough now: installed.
	d.Now = func() time.Time { return syncClock.Add(3 * 24 * time.Hour) }
	if code, out, _ := run(t, d); code != 0 || !strings.Contains(out, "upgraded k9s 0.50.6 -> 0.50.7") || !strings.Contains(out, "installed stern 1.30.0") {
		t.Fatalf("third run: code %d out %q", code, out)
	}
}

// Without minAge sync takes the newest release at once.
func TestSyncWithoutMinAge(t *testing.T) {
	src := &fakeSrc{
		versions: map[string][]string{"k9s": {"0.50.7"}},
		released: map[string]map[string]time.Time{"k9s": {"0.50.7": daysBefore(0.1)}},
	}
	d := testDeps(t, k9sLatest, src)
	d.Now = func() time.Time { return syncClock }
	if code, out, _ := run(t, d); code != 0 || out != "installed k9s 0.50.7\n" {
		t.Fatalf("code %d out %q", code, out)
	}
}

// A pin is never touched by minAge.
func TestSyncMinAgeLeavesPins(t *testing.T) {
	src := &fakeSrc{
		versions: map[string][]string{"k9s": {"0.50.7"}},
		released: map[string]map[string]time.Time{"k9s": {"0.50.7": daysBefore(0.1)}},
	}
	d := testDeps(t, "version: 1\nminAge: 3d\nclis:\n  k9s: {pin: 0.50.7}\n", src)
	d.Now = func() time.Time { return syncClock }
	if code, out, _ := run(t, d); code != 0 || out != "installed k9s 0.50.7\n" {
		t.Fatalf("code %d out %q", code, out)
	}
}

func TestOutdatedSaysSyncWaits(t *testing.T) {
	src := &fakeSrc{
		versions: map[string][]string{"k9s": {"0.50.5", "0.50.7"}, "stern": {"1.30.0", "1.31.0"}},
		released: map[string]map[string]time.Time{"k9s": {"0.50.7": daysBefore(1)}, "stern": {"1.31.0": daysBefore(10)}},
	}
	d := testDeps(t, "version: 1\nminAge: 3d\nclis:\n  k9s: {track: latest}\n  stern: {track: latest}\n", src)
	d.Now = func() time.Time { return syncClock }
	install(t, d, src, "k9s", "0.50.5")
	install(t, d, src, "stern", "1.30.0")
	code, out, _ := runOutdatedT(t, d)
	if code != 0 || out != "k9s 0.50.5 -> 0.50.7 (sync waits 2d)\nstern 1.30.0 -> 1.31.0\n" {
		t.Fatalf("code %d out %q", code, out)
	}
}
