// Package cron reads and edits the user's crontab. Only lines ending in
// "# dittybag" are ever touched; every other byte is written back as read.
package cron

import (
	"context"
	"fmt"
	"regexp"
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
	if ls := Lines(tab); len(ls) > 0 {
		return ls[0], true
	}
	return "", false
}

func isOurs(l string) bool {
	t := strings.TrimRight(l, " \t\r\n")
	if strings.HasPrefix(strings.TrimLeft(t, " \t"), "#") {
		return false // a user's comment, even one that reads "# dittybag"
	}
	return strings.HasSuffix(t, marker)
}

// Lines returns every dittybag line of tab, trailing whitespace removed.
func Lines(tab string) []string {
	var out []string
	for _, l := range strings.Split(tab, "\n") {
		if isOurs(l) {
			out = append(out, strings.TrimRight(l, " \t\r"))
		}
	}
	return out
}

var plainPath = regexp.MustCompile(`^[A-Za-z0-9_./@+:,=-]+$`)

// Line is the crontab entry that runs sync on weekdays at 11:10. A path with
// characters special to the shell is single-quoted; % is escaped for cron.
func Line(bin string) string {
	q := bin
	if !plainPath.MatchString(bin) {
		q = "'" + strings.ReplaceAll(bin, "'", `'\''`) + "'"
	}
	q = strings.ReplaceAll(q, "%", `\%`)
	return "10 11 * * 1-5 " + q + " sync " + marker
}

// strip returns tab without its dittybag lines. Everything else is kept
// byte for byte, including comments, blank lines and line endings.
func strip(tab string) string {
	var b strings.Builder
	for _, l := range strings.SplitAfter(tab, "\n") {
		if !isOurs(l) {
			b.WriteString(l)
		}
	}
	return b.String()
}

// Apply returns tab with every dittybag line replaced by one running bin.
func Apply(tab, bin string) string {
	rest := strip(tab)
	if rest != "" && !strings.HasSuffix(rest, "\n") {
		rest += "\n"
	}
	return rest + Line(bin) + "\n"
}

func write(ctx context.Context, r runner.StdinRunner, tab string) error {
	if _, _, err := r.RunStdin(ctx, []byte(tab), "crontab", "-"); err != nil {
		return fmt.Errorf("write crontab: %w", err)
	}
	return nil
}

// Install makes the crontab contain exactly one dittybag line running bin.
// Nothing is written when the crontab would not change.
func Install(ctx context.Context, r runner.StdinRunner, bin string) (newTab string, changed bool, err error) {
	tab, err := Read(ctx, r)
	if err != nil {
		return "", false, err
	}
	newTab = Apply(tab, bin)
	if newTab == tab {
		return tab, false, nil
	}
	if err := write(ctx, r, newTab); err != nil {
		return "", false, err
	}
	return newTab, true, nil
}

// Remove deletes every dittybag line. Nothing is written when there is none.
func Remove(ctx context.Context, r runner.StdinRunner) (changed bool, err error) {
	tab, err := Read(ctx, r)
	if err != nil {
		return false, err
	}
	if len(Lines(tab)) == 0 {
		return false, nil
	}
	return true, write(ctx, r, strip(tab))
}
