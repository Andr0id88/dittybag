package config

import (
	"testing"

	"github.com/Andr0id88/dittybag/internal/version"
)

func must(t *testing.T, s string) version.V {
	t.Helper()
	v, err := version.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func list(t *testing.T, ss ...string) []version.V {
	var out []version.V
	for _, s := range ss {
		out = append(out, must(t, s))
	}
	return out
}

func TestResolveLatestStaysInMajor(t *testing.T) {
	avail := list(t, "3.19.0", "3.19.2", "4.0.0", "4.1.0-rc.1")
	cur := must(t, "3.19.0")
	got, major, ok := Policy{Kind: TrackLatest}.Resolve(avail, &cur)
	if !ok || got.String() != "3.19.2" {
		t.Fatalf("got %v ok=%v", got, ok)
	}
	if major == nil || major.String() != "4.0.0" {
		t.Fatalf("newerMajor=%v", major)
	}
}

func TestResolveLatestNoCurrentTakesNewestStable(t *testing.T) {
	avail := list(t, "3.19.0", "3.19.2", "4.0.0", "4.1.0-rc.1")
	got, major, ok := Policy{Kind: TrackLatest}.Resolve(avail, nil)
	if !ok || got.String() != "4.0.0" || major != nil {
		t.Fatalf("got %v major=%v ok=%v", got, major, ok)
	}
}

func TestResolveTrackMinor(t *testing.T) {
	avail := list(t, "1.10.7", "1.11.2", "1.11.3", "1.12.0-beta.1")
	got, major, ok := Policy{Kind: TrackMinor, Major: 1, Minor: 11}.Resolve(avail, nil)
	if !ok || got.String() != "1.11.3" || major != nil {
		t.Fatalf("got %v major=%v ok=%v", got, major, ok)
	}
}

func TestResolvePinNeverMoves(t *testing.T) {
	avail := list(t, "1.10.7", "1.11.2", "1.11.3")
	got, _, ok := Policy{Kind: Pin, Pin: must(t, "1.10.7")}.Resolve(avail, nil)
	if !ok || got.String() != "1.10.7" {
		t.Fatalf("got %v ok=%v", got, ok)
	}
}

func TestResolvePinNotInAvailableStillReturnsPin(t *testing.T) {
	avail := list(t, "1.10.7", "1.11.3")
	got, _, ok := Policy{Kind: Pin, Pin: must(t, "1.9.0")}.Resolve(avail, nil)
	if !ok || got.String() != "1.9.0" {
		t.Fatalf("got %v ok=%v", got, ok)
	}
}

func TestResolveTrackMinorNoneAvailable(t *testing.T) {
	avail := list(t, "1.10.7", "1.11.3")
	if _, _, ok := (Policy{Kind: TrackMinor, Major: 9, Minor: 9}).Resolve(avail, nil); ok {
		t.Fatal("expected ok=false")
	}
}

func TestNextCycles(t *testing.T) {
	cur := must(t, "1.11.2")
	p := Policy{Kind: Pin, Pin: must(t, "1.10.7")}
	p = p.Next(&cur)
	if p.Kind != TrackMinor || p.Major != 1 || p.Minor != 10 {
		t.Fatalf("pin->minor: %+v", p)
	}
	p = p.Next(&cur)
	if p.Kind != TrackLatest {
		t.Fatalf("minor->latest: %+v", p)
	}
	if q := p.Next(nil); q.Kind != TrackLatest {
		t.Fatalf("latest with nil current must stay: %+v", q)
	}
	p = p.Next(&cur)
	if p.Kind != Pin || p.Pin.String() != "1.11.2" {
		t.Fatalf("latest->pin: %+v", p)
	}
}
