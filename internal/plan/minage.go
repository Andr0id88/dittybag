package plan

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/Andr0id88/kgear/internal/config"
	"github.com/Andr0id88/kgear/internal/version"
)

// WaitLeft is how much longer v must wait before it is minAge old. young
// is false when minAge is off, v is old enough, or its release date is
// unknown (an undated release counts as old enough).
func WaitLeft(cs CLIState, v version.V, minAge config.Age, now time.Time) (left time.Duration, young bool) {
	at, ok := cs.Released[v]
	if minAge <= 0 || !ok || at.IsZero() {
		return 0, false
	}
	left = time.Duration(minAge) - now.Sub(at)
	return left, left > 0
}

// WholeDays is a wait in days, rounded up, at least 1.
func WholeDays(d time.Duration) int {
	return max(1, int((d+24*time.Hour-1)/(24*time.Hour)))
}

// DaysLeft says a wait in whole days, rounded up: "1 day", "2 days".
func DaysLeft(d time.Duration) string {
	n := WholeDays(d)
	if n == 1 {
		return "1 day"
	}
	return fmt.Sprintf("%d days", n)
}

// heldBack is the words of a held-back notice; NoticeKey cuts there.
const heldBack = " held back by minAge"

// NoticeKey is what makes a notice the same as an earlier one: a
// held-back notice counts down every day, but is about one release.
func NoticeKey(n string) string {
	if i := strings.Index(n, heldBack+":"); i >= 0 {
		return n[:i+len(heldBack)]
	}
	return n
}

// HoldYoung applies cfg.MinAge for `kgear sync`: every tracked CLI keeps
// only the releases that are at least minAge old, and each release that
// is held back gets a notice. A tool left with no matching release is
// marked HeldBack, so the plan installs nothing for it instead of failing.
// Pins never move, so they are left alone, as are krew and helm.
func HoldYoung(cfg *config.Config, st State, now time.Time) (State, []string) {
	if cfg.MinAge <= 0 {
		return st, nil
	}
	out := st
	out.CLIs = maps.Clone(st.CLIs)
	var notices []string
	for _, name := range slices.Sorted(maps.Keys(cfg.CLIs)) {
		pol := cfg.CLIs[name]
		cs, ok := out.CLIs[name]
		if !ok || pol.Kind == config.Pin || cs.Err != nil {
			continue
		}
		target, _, resolved := pol.Resolve(cs.Available, cs.Current())
		var keep []version.V
		for _, v := range cs.Available {
			// The active version stays a candidate: sync never moves back.
			if _, young := WaitLeft(cs, v, cfg.MinAge, now); !young || (cs.Active != nil && *cs.Active == v) {
				keep = append(keep, v)
			}
		}
		if !resolved || len(keep) == len(cs.Available) {
			continue
		}
		if left, young := WaitLeft(cs, target, cfg.MinAge, now); young && (cs.Active == nil || *cs.Active != target) {
			notices = append(notices, fmt.Sprintf("%s %s%s: %s", name, target, heldBack,
				strings.Replace(DaysLeft(left), " ", " more ", 1)))
		}
		cs.Available = keep
		if _, _, ok := pol.Resolve(keep, cs.Current()); !ok {
			cs.HeldBack = true
		}
		out.CLIs[name] = cs
	}
	return out, notices
}
