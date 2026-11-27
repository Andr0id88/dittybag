// Package version parses and orders semantic versions.
package version

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// V is a parsed semantic version.
type V struct {
	Major, Minor, Patch int
	Pre                 string
}

// Parse accepts "v1.2.3", "1.2.3", "1.12.0-beta.1" and prefixed tags such as
// "kustomize/v5.4.3" (everything up to the last "/" is dropped).
func Parse(s string) (V, error) {
	orig := s
	if i := strings.LastIndex(s, "/"); i >= 0 {
		s = s[i+1:]
	}
	s = strings.TrimPrefix(s, "v")
	if i := strings.Index(s, "+"); i >= 0 {
		s = s[:i]
	}
	var pre string
	if i := strings.Index(s, "-"); i >= 0 {
		s, pre = s[:i], s[i+1:]
		if pre == "" {
			return V{}, fmt.Errorf("invalid version %q: empty prerelease", orig)
		}
	}
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return V{}, fmt.Errorf("invalid version %q: want MAJOR.MINOR.PATCH", orig)
	}
	var n [3]int
	for i, p := range parts {
		v, err := strconv.Atoi(p)
		if err != nil || v < 0 || p == "" || p[0] == '+' || p[0] == '-' {
			return V{}, fmt.Errorf("invalid version %q: bad number %q", orig, p)
		}
		n[i] = v
	}
	return V{Major: n[0], Minor: n[1], Patch: n[2], Pre: pre}, nil
}

// String renders the version without a leading "v".
func (v V) String() string {
	s := fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Patch)
	if v.Pre != "" {
		s += "-" + v.Pre
	}
	return s
}

// Dashed renders the version with dots turned to dashes, for file names.
func (v V) Dashed() string {
	return strings.ReplaceAll(v.String(), ".", "-")
}

// IsPre reports whether the version is a prerelease.
func (v V) IsPre() bool { return v.Pre != "" }

// Less reports whether v has lower semver precedence than o.
func (v V) Less(o V) bool {
	switch {
	case v.Major != o.Major:
		return v.Major < o.Major
	case v.Minor != o.Minor:
		return v.Minor < o.Minor
	case v.Patch != o.Patch:
		return v.Patch < o.Patch
	}
	switch {
	case v.Pre == o.Pre:
		return false
	case v.Pre == "":
		return false
	case o.Pre == "":
		return true
	}
	return comparePre(v.Pre, o.Pre) < 0
}

func comparePre(a, b string) int {
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(as) && i < len(bs); i++ {
		an, aerr := strconv.Atoi(as[i])
		bn, berr := strconv.Atoi(bs[i])
		switch {
		case aerr == nil && berr == nil:
			if an != bn {
				if an < bn {
					return -1
				}
				return 1
			}
		case aerr == nil:
			return -1
		case berr == nil:
			return 1
		default:
			if c := strings.Compare(as[i], bs[i]); c != 0 {
				return c
			}
		}
	}
	switch {
	case len(as) < len(bs):
		return -1
	case len(as) > len(bs):
		return 1
	}
	return 0
}

// Sort orders vs from newest to oldest.
func Sort(vs []V) {
	sort.Slice(vs, func(i, j int) bool { return vs[j].Less(vs[i]) })
}
