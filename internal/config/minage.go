package config

import (
	"fmt"
	"regexp"
	"strconv"
	"time"

	"go.yaml.in/yaml/v3"
)

// Age is a duration written in whole days or hours ("3d", "36h"): the
// minimum age a release must reach before `kgear sync` takes it.
type Age time.Duration

// MaxMinAge is the longest minAge accepted.
const MaxMinAge = Age(365 * 24 * time.Hour)

var ageRE = regexp.MustCompile(`^([0-9]+)([dh])$`)

// parseAge reads "3d", "36h" or "0".
func parseAge(node *yaml.Node) (Age, error) {
	bad := func() (Age, error) {
		return 0, policyErr(node, "bad value %q, want whole days or hours such as 3d or 36h (at most 365d)", node.Value)
	}
	if node.Kind != yaml.ScalarNode {
		return bad()
	}
	// 0 and a bare or null key are off, like an absent one.
	if node.Value == "0" || (node.Kind == yaml.ScalarNode && node.Tag == "!!null") {
		return 0, nil
	}
	m := ageRE.FindStringSubmatch(node.Value)
	if m == nil {
		return bad()
	}
	n, err := strconv.Atoi(m[1])
	if err != nil || n > 365*24 {
		return bad()
	}
	a := Age(time.Duration(n) * time.Hour)
	if m[2] == "d" {
		a *= 24
	}
	if a > MaxMinAge {
		return bad()
	}
	return a, nil
}

// String is the age as written: whole days as "3d", else hours "36h";
// zero is "0".
func (a Age) String() string {
	d := time.Duration(a)
	switch {
	case d == 0:
		return "0"
	case d%(24*time.Hour) == 0:
		return fmt.Sprintf("%dd", d/(24*time.Hour))
	}
	return fmt.Sprintf("%dh", d/time.Hour)
}

// IsZero reports whether minAge is off; an off minAge is not written.
func (a Age) IsZero() bool { return a == 0 }

// MarshalYAML writes the age as String does.
func (a Age) MarshalYAML() (any, error) { return a.String(), nil }
