// Package config holds version policy and configuration handling.
package config

import "github.com/Andr0id88/dittybag/internal/version"

// PolicyKind selects how a CLI's target version is chosen.
type PolicyKind int

const (
	// Pin keeps an exact version.
	Pin PolicyKind = iota
	// TrackMinor follows patch releases within Major.Minor.
	TrackMinor
	// TrackLatest follows the newest stable release within the current major.
	TrackLatest
)

// Policy is a version policy for one CLI.
type Policy struct {
	Kind         PolicyKind
	Pin          version.V
	Major, Minor int
}

// Resolve picks the target version from available. Prereleases are never
// auto-selected. newerMajor is the newest stable of a higher major under
// TrackLatest with a known current version, so callers can offer it.
func (p Policy) Resolve(available []version.V, current *version.V) (target version.V, newerMajor *version.V, ok bool) {
	switch p.Kind {
	case Pin:
		return p.Pin, nil, true
	case TrackMinor:
		for _, v := range available {
			if v.IsPre() || v.Major != p.Major || v.Minor != p.Minor {
				continue
			}
			if !ok || target.Less(v) {
				target, ok = v, true
			}
		}
		return target, nil, ok
	case TrackLatest:
		var higher version.V
		haveHigher := false
		for _, v := range available {
			if v.IsPre() {
				continue
			}
			if current != nil && v.Major != current.Major {
				if v.Major > current.Major && (!haveHigher || higher.Less(v)) {
					higher, haveHigher = v, true
				}
				continue
			}
			if !ok || target.Less(v) {
				target, ok = v, true
			}
		}
		if haveHigher {
			newerMajor = &higher
		}
		return target, newerMajor, ok
	}
	return version.V{}, nil, false
}

// Next cycles the policy for the TUI: Pin -> TrackMinor of the pinned
// major.minor -> TrackLatest -> Pin of current. From TrackLatest with no
// current version the policy is returned unchanged.
func (p Policy) Next(current *version.V) Policy {
	switch p.Kind {
	case Pin:
		return Policy{Kind: TrackMinor, Major: p.Pin.Major, Minor: p.Pin.Minor}
	case TrackMinor:
		return Policy{Kind: TrackLatest}
	default:
		if current == nil {
			return p
		}
		return Policy{Kind: Pin, Pin: *current}
	}
}
