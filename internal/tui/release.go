package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/Andr0id88/kgear/internal/config"
	"github.com/Andr0id88/kgear/internal/version"
)

// ageWords says a minAge in words: "3 days", "36 hours", "1 day".
func ageWords(a config.Age) string {
	d := time.Duration(a)
	unit, n := "hour", int(d/time.Hour)
	if d%(24*time.Hour) == 0 {
		unit, n = "day", int(d/(24*time.Hour))
	}
	if n != 1 {
		unit += "s"
	}
	return fmt.Sprintf("%d %s", n, unit)
}

// channel is what kind of release v is: stable, or from its prerelease
// identifier alpha, beta, rc, else pre.
func channel(v version.V) string {
	if !v.IsPre() {
		return "stable"
	}
	p := strings.ToLower(v.Pre)
	for _, c := range []string{"alpha", "beta", "rc"} {
		if strings.HasPrefix(p, c) {
			return c
		}
	}
	return "pre"
}

// channelTone is how a channel is drawn: stable quietly, the rest in the
// warning tone. The channel is always written out, so the tone only adds.
func channelTone(c string) tone {
	if c == "stable" {
		return toneDim
	}
	return toneWarn
}

// releaseAge says how long ago a release was published at now: today, 3
// days ago, 5 weeks ago, 8 months ago, 1 year ago (from 365 days); short
// gives 3d, 5w, 8mo, 1y. A zero time is unknown: "".
func releaseAge(now, at time.Time, short bool) string {
	if at.IsZero() {
		return ""
	}
	days := int(now.Sub(at).Hours() / 24)
	if days <= 0 {
		return "today"
	}
	n, unit, abbr := days, "day", "d"
	switch {
	case days >= 365:
		n, unit, abbr = days/365, "year", "y"
	case days >= 60:
		n, unit, abbr = days/30, "month", "mo"
	case days >= 14:
		n, unit, abbr = days/7, "week", "w"
	}
	if short {
		return fmt.Sprintf("%d%s", n, abbr)
	}
	if n != 1 {
		unit += "s"
	}
	return fmt.Sprintf("%d %s ago", n, unit)
}
