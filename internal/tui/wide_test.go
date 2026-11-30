package tui

import (
	"context"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
)

// wideModel is the stress model of the fit tests.
func wideModel(t *testing.T) Model {
	t.Helper()
	d, st := kubectlInstalled(t)
	d.FirstRun = true
	d.Adopted = []string{"cli:kubectl", "krew:neat", "helm-repo:a", "helm-plugin:diff"}
	d.Version = "v0.2.0-with-a-long-suffix"
	d.CronStatus = func(context.Context) ([]string, error) {
		return []string{"10 11 * * 1-5 /opt/dittybag sync # dittybag"}, nil
	}
	return newTestModel(t, d, st)
}

// checkCentred checks that the screen at w x h is the screen at
// maxFrameWidth x h shifted right by the left margin: every line starts
// with the margin in spaces, the framed lines are exactly maxFrameWidth
// wide after it, and nothing passes the terminal's edge.
func checkCentred(t *testing.T, what string, wide, capped Model, w, h int) {
	t.Helper()
	margin := (w - maxFrameWidth) / 2
	lines, want := wide.screenLines(), capped.screenLines()
	if len(lines) != h || len(want) != h {
		t.Fatalf("%s %dx%d: %d lines (capped %d), want %d", what, w, h, len(lines), len(want), h)
	}
	if l := wide.layout(); l.x != margin || l.width != maxFrameWidth {
		t.Fatalf("%s %dx%d: layout x %d width %d, want %d and %d", what, w, h, l.x, l.width, margin, maxFrameWidth)
	}
	pad := strings.Repeat(" ", margin)
	for i, l := range lines {
		if lw := lipgloss.Width(l); lw > w {
			t.Fatalf("%s %dx%d line %d: width %d > %d", what, w, h, i, lw, w)
		}
		if !strings.HasPrefix(l, pad) {
			t.Fatalf("%s %dx%d line %d: no %d-space margin: %q", what, w, h, i, margin, plain(l))
		}
		if l != pad+want[i] {
			t.Fatalf("%s %dx%d line %d differs from the %d-wide frame:\n%q\nwant\n%q", what, w, h, i, maxFrameWidth, plain(l), plain(pad+want[i]))
		}
		if !wide.layout().framed || i == 0 || i >= h-2 {
			continue
		}
		p := []rune(plain(l)[margin:])
		if len(p) != maxFrameWidth || !strings.ContainsRune("╭│╰", p[0]) || !strings.ContainsRune("╮│╯", p[len(p)-1]) {
			t.Fatalf("%s %dx%d line %d not a %d-wide framed line: %q", what, w, h, i, maxFrameWidth, plain(l))
		}
	}
	// Header and key bar start where the panel does: their text is the
	// capped screen's, one margin in.
	for _, i := range []int{0, h - 1} {
		if got := plain(lines[i])[:margin]; strings.TrimSpace(got) != "" {
			t.Fatalf("%s %dx%d line %d: text in the margin: %q", what, w, h, i, plain(lines[i]))
		}
	}
}

// On a wide terminal the frame is capped and centred, in every mode.
func TestWideFrameCentred(t *testing.T) {
	for _, size := range [][2]int{{200, 50}, {330, 80}, {maxFrameWidth + 51, 40}} {
		for _, ms := range modeSetups {
			wide := ms.setup(t, resize(t, wideModel(t), size[0], size[1]))
			capped := ms.setup(t, resize(t, wideModel(t), maxFrameWidth, size[1]))
			checkCentred(t, ms.name, wide, capped, size[0], size[1])
		}
		for _, s := range healthSetups {
			wide := s.setup(t, resize(t, healthScreenModel(t), size[0], size[1]))
			capped := s.setup(t, resize(t, healthScreenModel(t), maxFrameWidth, size[1]))
			checkCentred(t, s.name, wide, capped, size[0], size[1])
		}
	}
}

// Up to one column past the cap there is no margin: an odd column goes to
// the right, and 150 and below render as before.
func TestFrameMarginAtTheCap(t *testing.T) {
	for _, c := range []struct{ w, x, fw int }{{80, 0, 80}, {149, 0, 149}, {150, 0, 150}, {151, 0, 150}, {152, 1, 150}, {153, 1, 150}, {330, 90, 150}} {
		m := resize(t, wideModel(t), c.w, 40)
		if l := m.layout(); l.x != c.x || l.width != c.fw {
			t.Fatalf("%d: layout x %d width %d, want %d and %d", c.w, l.x, l.width, c.x, c.fw)
		}
		for i, l := range m.screenLines() {
			if lw := lipgloss.Width(l); lw > c.w {
				t.Fatalf("%d line %d: width %d", c.w, i, lw)
			}
		}
	}
	// 151 draws exactly what 150 draws.
	a := resize(t, wideModel(t), 150, 40).screenLines()
	b := resize(t, wideModel(t), 151, 40).screenLines()
	if strings.Join(a, "\n") != strings.Join(b, "\n") {
		t.Fatalf("151 differs from 150:\n%s\nvs\n%s", plain(strings.Join(b, "\n")), plain(strings.Join(a, "\n")))
	}
}

// The details pane sits beside the list inside the capped frame, not at
// the terminal's right edge.
func TestDetailsPaneAdjacentWhenWide(t *testing.T) {
	m := resize(t, wideModel(t), 330, 80)
	l := m.layout()
	if l.details.w == 0 || l.details.x != l.list.x+l.list.w+1 || l.details.x+l.details.w != maxFrameWidth-1 {
		t.Fatalf("layout list %+v details %+v", l.list, l.details)
	}
	lines := strings.Split(plain(view(m)), "\n")
	col := l.x + l.sepX()
	for _, y := range []int{1, l.body.y, len(lines) - 3} {
		r := []rune(lines[y])
		if col >= len(r) || !strings.ContainsRune("┬│┴", r[col]) {
			t.Fatalf("line %d: no separator at column %d: %q", y, col, lines[y])
		}
		if len(r) != l.x+maxFrameWidth {
			t.Fatalf("line %d: %d columns, want %d: %q", y, len(r), l.x+maxFrameWidth, lines[y])
		}
	}
}

// Clicks use frame-relative positions; the margins do nothing.
func TestMouseWideMargins(t *testing.T) {
	d, st := systemState(t)
	m := resize(t, newTestModel(t, d, st), 330, 80)
	l := m.layout()
	if l.x != 90 {
		t.Fatalf("margin %d", l.x)
	}
	// A click on a row selects it.
	x, y := screenPos(t, m, "k9s")
	if x < l.x {
		t.Fatalf("k9s at column %d, inside the margin", x)
	}
	m = update(t, m, click(x+1, y))
	if r, _ := m.currentRow(); r.name != "k9s" || r.ticked {
		t.Fatalf("click on k9s selected %s ticked %v", r.name, r.ticked)
	}
	// The same line in either margin does nothing; so does the tab line.
	before := m
	_, sy := screenPos(t, m, "stern")
	for _, c := range [][2]int{{0, sy}, {l.x - 1, sy}, {l.x + maxFrameWidth, sy}, {329, sy}, {0, l.tabsY}, {l.x - 1, l.tabsY}, {l.x + maxFrameWidth + 5, l.tabsY}} {
		if m = update(t, m, click(c[0], c[1])); m.cursor != before.cursor || m.tab != before.tab || m.computeCounts() != before.computeCounts() {
			t.Fatalf("click at %v changed the screen", c)
		}
	}
	// The frame-relative column of a margin click would hit the marker or
	// a tab; it must not.
	if m = update(t, m, click(l.rows.x+markerX, sy)); m.cursor != before.cursor {
		t.Fatalf("click at the unshifted marker column moved the cursor")
	}
	// A click on the marker toggles it.
	x, y = screenPos(t, m, "stern")
	m = update(t, m, click(x-2, y))
	if r, _ := m.currentRow(); r.name != "stern" || r.ticked {
		t.Fatalf("marker click on stern: %s ticked %v", r.name, r.ticked)
	}
	if m = press(t, m, "ctrl+z"); !m.inDraft(itemKey{kindCLI, "stern"}) {
		t.Fatalf("marker click not undoable")
	}
	// A click on a tab label switches to it.
	lines := strings.Split(plain(view(m)), "\n")
	i := strings.Index(lines[1], "Helm repos")
	if i < 0 {
		t.Fatalf("no Helm repos tab: %q", lines[1])
	}
	m = update(t, m, click(len([]rune(lines[1][:i]))+1, 1))
	if m.tab != tabRepos {
		t.Fatalf("tab click: tab %d\n%s", m.tab, lines[1])
	}
}
