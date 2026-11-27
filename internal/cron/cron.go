// Package cron reads the user's crontab to find dittybag's line.
package cron

import (
	"context"
	"strings"

	"github.com/Andr0id88/dittybag/internal/runner"
)

const marker = "# dittybag"

// Read returns the current crontab. A user without a crontab yields "", nil;
// any other failure is an error.
func Read(ctx context.Context, r runner.Runner) (string, error) {
	out, stderr, err := r.Run(ctx, nil, "crontab", "-l")
	if err != nil {
		if strings.Contains(string(stderr), "no crontab for") {
			return "", nil
		}
		return "", err
	}
	return string(out), nil
}

// Find returns the line of tab that ends with "# dittybag", ignoring
// trailing whitespace, with that whitespace removed.
func Find(tab string) (line string, ok bool) {
	for _, l := range strings.Split(tab, "\n") {
		l = strings.TrimRight(l, " \t\r")
		if strings.HasSuffix(l, marker) {
			return l, true
		}
	}
	return "", false
}
