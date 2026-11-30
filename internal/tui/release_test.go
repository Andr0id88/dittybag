package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	"charm.land/lipgloss/v2"

	"github.com/Andr0id88/kgear/internal/plan"
	"github.com/Andr0id88/kgear/internal/version"
)

func TestChannel(t *testing.T) {
	for in, want := range map[string]string{
		"1.36.7": "stable", "1.38.0-alpha.3": "alpha", "1.38.0-beta.0": "beta",
		"1.38.0-rc.1": "rc", "1.38.0-rc1": "rc", "1.38.0-RC.2": "rc", "1.38.0-pre": "pre",
		"1.38.0-Alpha1": "alpha", "1.38.0-dev.1": "pre", "1.38.0-0.1": "pre",
	} {
		if got := channel(mustV(t, in)); got != want {
			t.Errorf("channel(%s) = %q, want %q", in, got, want)
		}
	}
}

func TestReleaseAge(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		ago         time.Duration
		long, short string
	}{
		{0, "today", "today"},
		{5 * time.Hour, "today", "today"},
		{-3 * time.Hour, "today", "today"}, // a clock behind GitHub's
		{30 * time.Hour, "1 day ago", "1d"},
		{3 * 24 * time.Hour, "3 days ago", "3d"},
		{13 * 24 * time.Hour, "13 days ago", "13d"},
		{14 * 24 * time.Hour, "2 weeks ago", "2w"},
		{37 * 24 * time.Hour, "5 weeks ago", "5w"},
		{60 * 24 * time.Hour, "2 months ago", "2mo"},
		{245 * 24 * time.Hour, "8 months ago", "8mo"},
		{364 * 24 * time.Hour, "12 months ago", "12mo"},
		{365 * 24 * time.Hour, "1 year ago", "1y"},
		{400 * 24 * time.Hour, "1 year ago", "1y"},
		{800 * 24 * time.Hour, "2 years ago", "2y"},
	} {
		if got := releaseAge(now, now.Add(-c.ago), false); got != c.long {
			t.Errorf("%v: %q, want %q", c.ago, got, c.long)
		}
		if got := releaseAge(now, now.Add(-c.ago), true); got != c.short {
			t.Errorf("%v short: %q, want %q", c.ago, got, c.short)
		}
	}
	if got := releaseAge(now, time.Time{}, false); got != "" {
		t.Errorf("no date: %q", got)
	}
}

var testNow = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

func daysAgo(n int) time.Time { return testNow.Add(-time.Duration(n) * 24 * time.Hour) }

// talosDated is talosState with release dates and a fixed clock.
func talosDated(t *testing.T) (Deps, plan.State) {
	d, st := talosState(t)
	cs := st.CLIs["talosctl"]
	cs.Released = map[version.V]time.Time{
		mustV(t, "1.12.0-beta.1"): daysAgo(2), mustV(t, "1.11.3"): daysAgo(3),
		mustV(t, "1.11.2"): daysAgo(37), mustV(t, "1.10.7"): daysAgo(245), mustV(t, "1.9.6"): daysAgo(400),
	}
	st.CLIs["talosctl"] = cs
	return d, st
}

func atTestNow(m Model) Model {
	m.now = func() time.Time { return testNow }
	return m
}

// Each picker row says the channel and the age; the newest stable is
// latest and every minor line names its newest.
func TestPickerShowsChannelAndAge(t *testing.T) {
	d, st := talosDated(t)
	m := atTestNow(resize(t, moveTo(t, newTestModel(t, d, st), "talosctl"), 100, 30))
	m = press(t, m, "enter")
	for v, want := range map[string][]string{
		"1.11.3": {"stable", "3 days ago", "installed", "active", "latest"},
		"1.10.7": {"stable", "8 months ago", "installed", "newest 1.10"},
		"1.11.2": {"stable", "5 weeks ago"},
		"1.9.6":  {"stable", "1 year ago", "newest 1.9"},
	} {
		l := pickRow(m, v)
		for _, w := range want {
			if !strings.Contains(l, w) {
				t.Fatalf("%s: missing %q in %q\n%s", v, w, l, plain(view(m)))
			}
		}
	}
	if l := pickRow(m, "1.11.2"); strings.Contains(l, "newest") || strings.Contains(l, "latest") {
		t.Fatalf("1.11.2 is not the newest of its line: %q", l)
	}
	m = press(t, m, "ctrl+p")
	l := pickRow(m, "1.12.0-beta.1")
	if !strings.Contains(l, "beta") || !strings.Contains(l, "2 days ago") || strings.Contains(l, "stable") || strings.Contains(l, "latest") {
		t.Fatalf("prerelease row %q", l)
	}
	// The channel is text, also in mono: never only a colour.
	if l := pickRow(withTheme(m, ThemeMono), "1.12.0-beta.1"); !strings.Contains(l, "beta") {
		t.Fatalf("mono prerelease row %q", l)
	}
}

// Without dates (a source that has none) the rows show no age, and the
// channel still.
func TestPickerWithoutDates(t *testing.T) {
	d, st := talosState(t)
	m := atTestNow(resize(t, moveTo(t, newTestModel(t, d, st), "talosctl"), 120, 30))
	m = press(t, m, "enter")
	if l := pickRow(m, "1.11.2"); !strings.Contains(l, "stable") || strings.Contains(l, "ago") || strings.Contains(l, "today") {
		t.Fatalf("row %q", l)
	}
}

// Releases the picker fetched itself get their dates from Released.
func TestPickerFetchedVersionsGetDates(t *testing.T) {
	d, st := kubectlInstalled(t)
	d.Versions = func(context.Context, string) ([]version.V, error) {
		return []version.V{mustV(t, "1.34.2"), mustV(t, "1.33.6")}, nil
	}
	d.Released = func(tool string) map[version.V]time.Time {
		if tool != "kubectl" {
			t.Errorf("dates of %s", tool)
		}
		return map[version.V]time.Time{mustV(t, "1.33.6"): daysAgo(21)}
	}
	m := atTestNow(resize(t, moveTo(t, newTestModel(t, d, st), "kubectl"), 100, 30))
	m = pressDrive(t, m, "enter")
	if l := pickRow(m, "1.33.6"); !strings.Contains(l, "3 weeks ago") {
		t.Fatalf("row %q\n%s", l, plain(view(m)))
	}
	m = press(t, m, "esc", "enter") // reopened from what was fetched
	if l := pickRow(m, "1.33.6"); !strings.Contains(l, "3 weeks ago") {
		t.Fatalf("reopened row %q", l)
	}
}

// The picker fits the narrow details pane: a 34-cell row keeps the
// version, the channel and the age.
func TestPickerRowsFitThePane(t *testing.T) {
	d, st := talosDated(t)
	for _, size := range [][2]int{{60, 15}, {120, 30}, {150, 40}} {
		m := atTestNow(resize(t, moveTo(t, newTestModel(t, d, st), "talosctl"), size[0], size[1]))
		m = press(t, m, "enter", "ctrl+p")
		w, _ := m.pickArea()
		for _, l := range m.pickerLines(w, 30) {
			if lw := len([]rune(plain(l))); lw > w {
				t.Fatalf("%v: line %d > %d: %q", size, lw, w, plain(l))
			}
		}
		for _, th := range Themes {
			lines := withTheme(m, th).screenLines()
			if len(lines) != size[1] {
				t.Fatalf("%s %v: %d lines", th, size, len(lines))
			}
			for _, l := range lines {
				if lipgloss.Width(l) > size[0] {
					t.Fatalf("%s %v: wide line %q", th, size, plain(l))
				}
			}
		}
		// The row keeps its channel and label; the age too where it fits
		// beside them (in the 34- and 42-cell pane with prereleases shown
		// it gives way to the labels).
		l := pickRow(m, "1.10.7")
		hasAge := strings.Contains(l, "8 months ago") || strings.Contains(l, "8mo")
		if !strings.Contains(l, "stable") || !strings.Contains(l, "newest 1.10") || (size[0] < 110 && !hasAge) {
			t.Fatalf("%v: row %q", size, l)
		}
	}
}

// The details pane lists available releases with channel and age, and
// says how old the version apply moves to is.
func TestDetailsReleaseAges(t *testing.T) {
	d, st := talosDated(t)
	cs := st.CLIs["talosctl"]
	a := mustV(t, "1.11.2")
	cs.Installed, cs.Active = []version.V{a}, &a
	st.CLIs["talosctl"] = cs
	m := atTestNow(moveTo(t, resize(t, newTestModel(t, d, st), 150, 40), "talosctl"))
	v := paneText(m)
	for _, want := range []string{
		"● 1.11.2 active · stable · 5w",
		"available 1.11.3 stable · 3 days ago",
		"1.10.7 stable · 8 months ago",
		"on apply update to 1.11.3 · 3 days ago",
	} {
		if !strings.Contains(v, want) {
			t.Fatalf("missing %q:\n%s", want, v)
		}
	}
	if strings.Contains(v, "beta") {
		t.Fatalf("prerelease listed:\n%s", v)
	}
}

// A pin with a newer release in its major: the pane says how old it is.
func TestDetailsPinnedNewerAge(t *testing.T) {
	d, st := talosDated(t)
	d.Config.CLIs["talosctl"] = pinned(t, "1.11.2")
	cs := st.CLIs["talosctl"]
	a := mustV(t, "1.11.2")
	cs.Installed, cs.Active = []version.V{a}, &a
	st.CLIs["talosctl"] = cs
	m := atTestNow(moveTo(t, resize(t, newTestModel(t, d, st), 150, 40), "talosctl"))
	if v := paneText(m); !strings.Contains(v, "pinned · 1.11.3 available") || !strings.Contains(v, "newer 1.11.3 · 3 days ago") {
		t.Fatalf("pane:\n%s", v)
	}
}

// pickRow is the plain picker row holding v, from the picker alone (in a
// wide window the table beside it holds versions too).
func pickRow(m Model, v string) string {
	w, h := m.pickArea()
	for _, l := range m.pickerLines(w, h) {
		l = plain(l)
		if strings.Contains(l, " "+v+" ") || strings.HasSuffix(l, " "+v) {
			return l
		}
	}
	return ""
}

// Where a long prerelease leaves no room for its age, the pane shows the
// channel alone rather than a cut "alpha ·…".
func TestDetailsDropsAgeThatDoesNotFit(t *testing.T) {
	d, st := talosDated(t)
	cs := st.CLIs["talosctl"]
	long := mustV(t, "1.15.0-alpha.2")
	cs.Available = append(cs.Available, long)
	cs.Released[long] = daysAgo(28)
	st.CLIs["talosctl"] = cs
	m := atTestNow(moveTo(t, resize(t, newTestModel(t, d, st), 120, 30), "talosctl"))
	m = press(t, m, "enter", "ctrl+p", "esc")
	v := paneText(m)
	if !strings.Contains(v, "1.15.0-alpha.2 alpha") || strings.Contains(v, "·…") || strings.Contains(v, "· …") {
		t.Fatalf("pane:\n%s", v)
	}
}

// At 60x15 with the prereleases shown, the landmark labels stay whole:
// the age gives way first, and latest comes before installed.
func TestPickerKeepsLabelsWhenNarrow(t *testing.T) {
	d, st := talosDated(t)
	for _, size := range [][2]int{{60, 15}, {120, 30}} {
		m := atTestNow(resize(t, moveTo(t, newTestModel(t, d, st), "talosctl"), size[0], size[1]))
		m = press(t, m, "enter", "ctrl+p")
		for v, label := range map[string]string{"1.11.3": "latest", "1.10.7": "newest 1.10"} {
			m = pickTo(t, m, v)
			if l := pickRow(m, v); !strings.Contains(l, label) {
				t.Fatalf("%v: %s row %q lost %q", size, v, l, label)
			}
		}
	}
}
