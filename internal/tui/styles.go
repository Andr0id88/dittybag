package tui

import (
	"charm.land/lipgloss/v2"
)

// styles is the palette: one accent colour plus the three status colours,
// each picked for the terminal's background.
type styles struct {
	dark bool

	brand, accent, accentBold lipgloss.Style
	text, bold, dim, faint    lipgloss.Style
	ok, warn, err             lipgloss.Style

	tabActive, tabIdle lipgloss.Style
	ruleActive, rule   lipgloss.Style
	cursorBar          lipgloss.Style
	banner             lipgloss.Style
	key                lipgloss.Style
}

func newStyles(dark bool) styles {
	ld := lipgloss.LightDark(dark)
	accent := ld(lipgloss.Color("#5B4BD5"), lipgloss.Color("#A99BFF"))
	text := ld(lipgloss.Color("#1F2328"), lipgloss.Color("#E6E6E6"))
	dim := ld(lipgloss.Color("#6E7781"), lipgloss.Color("#8B949E"))
	faint := ld(lipgloss.Color("#AFB8C1"), lipgloss.Color("#484F58"))
	green := ld(lipgloss.Color("#1A7F37"), lipgloss.Color("#56D364"))
	yellow := ld(lipgloss.Color("#9A6700"), lipgloss.Color("#E3B341"))
	red := ld(lipgloss.Color("#CF222E"), lipgloss.Color("#FF7B72"))

	s := lipgloss.NewStyle
	return styles{
		dark:       dark,
		brand:      s().Foreground(accent).Bold(true),
		accent:     s().Foreground(accent),
		accentBold: s().Foreground(accent).Bold(true),
		text:       s().Foreground(text),
		bold:       s().Foreground(text).Bold(true),
		dim:        s().Foreground(dim),
		faint:      s().Foreground(faint),
		ok:         s().Foreground(green),
		warn:       s().Foreground(yellow),
		err:        s().Foreground(red),
		tabActive:  s().Foreground(accent).Bold(true),
		tabIdle:    s().Foreground(dim),
		ruleActive: s().Foreground(accent),
		rule:       s().Foreground(faint),
		cursorBar:  s().Foreground(accent).Bold(true),
		banner:     s().Foreground(accent),
		key:        s().Foreground(text).Bold(true),
	}
}
