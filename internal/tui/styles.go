package tui

import (
	"fmt"
	"image/color"
	"slices"
	"strings"

	"charm.land/bubbles/v2/textinput"
	"charm.land/lipgloss/v2"
)

// Theme names, in the order T cycles through them.
const (
	ThemeDittybag = "dittybag" // the designed palette, for dark and light backgrounds
	ThemeTerminal = "terminal" // only the terminal's 16 ANSI colours
	ThemeMono     = "mono"     // no colour: bold, faint, reverse and underline
)

// Themes lists the theme names.
var Themes = []string{ThemeDittybag, ThemeTerminal, ThemeMono}

// ValidTheme reports whether name is a theme.
func ValidTheme(name string) bool { return slices.Contains(Themes, name) }

// ResolveTheme picks the theme: NO_COLOR (any non-empty value) forces mono;
// else the --theme flag, else DITTYBAG_THEME, else the saved preference,
// else dittybag. An unknown flag or environment value is an error; an
// unknown saved value is skipped and notice says so.
func ResolveTheme(flag, env, saved, noColor string) (name, notice string, err error) {
	if noColor != "" {
		return ThemeMono, "", nil
	}
	for _, c := range []struct{ what, v string }{{"--theme", flag}, {"DITTYBAG_THEME", env}} {
		if c.v == "" {
			continue
		}
		if !ValidTheme(c.v) {
			return "", "", fmt.Errorf("%s: unknown theme %q (choose %s)", c.what, c.v, strings.Join(Themes, ", "))
		}
		return c.v, "", nil
	}
	if saved != "" && !ValidTheme(saved) {
		return ThemeDittybag, fmt.Sprintf("ui.yaml names an unknown theme %q; using %s", saved, ThemeDittybag), nil
	}
	if saved != "" {
		return saved, "", nil
	}
	return ThemeDittybag, "", nil
}

// nextTheme is the theme after name in Themes.
func nextTheme(name string) string {
	i := slices.Index(Themes, name)
	return Themes[(i+1)%len(Themes)]
}

// theme is a palette as semantic roles. A nil colour is no colour: the
// role is drawn with attributes only (mono) or in the terminal's default.
type theme struct {
	name string
	// attrsOnly: no colour at all; meaning is carried by bold, faint,
	// reverse and underline, and badges are bracketed.
	attrsOnly bool
	// faintDim draws the dim and faint roles with the faint attribute
	// instead of a colour (terminal, mono): bright black is the background
	// colour in some 16-colour schemes.
	faintDim bool
	// reverseSel draws the selected row in reverse video instead of on a
	// background colour, which no 16-colour scheme can be trusted with.
	reverseSel bool
	// bracketKeys draws keys as [key] in bold instead of on a subtle
	// background, which 16 colours cannot promise either (colour 7 is a
	// mid grey in many light schemes).
	bracketKeys bool

	text, dim, faint, accent color.Color
	ok, warn, err            color.Color
	sel                      color.Color // background of the selected row
	pillFg, pillBg, pillDim  color.Color // the active tab, hot keys
	badgeFg, badgeBg         color.Color // a key in the key bar
	onStatus                 color.Color // text on an ok, warn or err background
	border                   color.Color
	barFull, barEmpty        color.Color
	barFullCh, barEmptyCh    string
}

// newTheme builds the named theme for a dark or light background.
func newTheme(name string, dark bool) theme {
	switch name {
	case ThemeTerminal:
		return theme{
			name: name, faintDim: true, reverseSel: true, bracketKeys: true,
			accent: lipgloss.Magenta, ok: lipgloss.Green, warn: lipgloss.Yellow, err: lipgloss.Red,
			// Black is the one text colour that reads on magenta, green,
			// yellow and red in dark and light schemes alike.
			pillFg: lipgloss.Black, pillBg: lipgloss.Magenta, pillDim: lipgloss.Black,
			onStatus: lipgloss.Black,
			border:   lipgloss.BrightBlack,
			barFull:  lipgloss.Magenta, barEmpty: lipgloss.BrightBlack,
			barFullCh: "█", barEmptyCh: "░",
		}
	case ThemeMono:
		return theme{name: name, attrsOnly: true, faintDim: true, reverseSel: true, bracketKeys: true, barFullCh: "#", barEmptyCh: "-"}
	}
	ld := lipgloss.LightDark(dark)
	c := func(light, dark string) color.Color { return ld(lipgloss.Color(light), lipgloss.Color(dark)) }
	accent := c("#5B4BD5", "#B4A7FF")
	return theme{
		name:   ThemeDittybag,
		text:   c("#1F2328", "#E6EDF3"),
		dim:    c("#57606A", "#A0A8B4"),
		faint:  c("#8C959F", "#7D8590"),
		accent: accent,
		ok:     c("#1A7F37", "#56D364"),
		warn:   c("#9A6700", "#E3B341"),
		err:    c("#CF222E", "#FF7B72"),
		// Opaque enough to show over a translucent background with an
		// image behind it; every text role stays readable on it.
		sel:     c("#E9E5FF", "#3A3466"),
		pillFg:  c("#FFFFFF", "#14102B"),
		pillBg:  accent,
		pillDim: c("#D9D3FF", "#4B3F99"),
		badgeFg: c("#1F2328", "#E6EDF3"),
		badgeBg: c("#E6E9EE", "#343A46"),
		// On the status colours: white on the dark light-theme ones, near
		// black on the bright dark-theme ones.
		onStatus:  c("#FFFFFF", "#0D1117"),
		border:    c("#D0D7DE", "#4A515B"),
		barFull:   accent,
		barEmpty:  c("#D0D7DE", "#4A515B"),
		barFullCh: "█", barEmptyCh: "░",
	}
}

// styles are the theme's roles as Lip Gloss styles. Text that carries
// meaning (dim, faint, section headers) stays readable on a translucent
// dark background; only borders and rules use the quietest tone.
type styles struct {
	dark bool
	th   theme

	brand, accent, accentBold lipgloss.Style
	text, bold, dim, faint    lipgloss.Style
	ok, warn, err             lipgloss.Style

	tabActive, tabActiveDim, tabIdle lipgloss.Style
	ruleActive, rule                 lipgloss.Style
	cursorBar                        lipgloss.Style
	banner                           lipgloss.Style
	key                              lipgloss.Style
	badge, badgeHot                  lipgloss.Style
	section                          lipgloss.Style
	label                            lipgloss.Style
	// selected is the background of the row under the cursor; it is laid
	// under every piece of that row (see onSel).
	selected lipgloss.Style
	// headline backgrounds of the result screen.
	headOK, headWarn, headErr lipgloss.Style
	barFull, barEmpty         lipgloss.Style
}

// fg is a style in colour c; nil leaves the terminal's default.
func fg(c color.Color) lipgloss.Style {
	s := lipgloss.NewStyle()
	if c != nil {
		s = s.Foreground(c)
	}
	return s
}

// on is a style of colour f on background b; nil leaves either out.
func on(f, b color.Color) lipgloss.Style {
	s := fg(f)
	if b != nil {
		s = s.Background(b)
	}
	return s
}

func newStyles(th theme, dark bool) styles {
	dim, faint := fg(th.dim), fg(th.faint)
	if th.faintDim {
		dim, faint = lipgloss.NewStyle().Faint(true), lipgloss.NewStyle().Faint(true)
	}
	s := styles{
		dark:       dark,
		th:         th,
		brand:      fg(th.accent).Bold(true),
		accent:     fg(th.accent),
		accentBold: fg(th.accent).Bold(true),
		text:       fg(th.text),
		bold:       fg(th.text).Bold(true),
		dim:        dim,
		faint:      faint,
		ok:         fg(th.ok),
		warn:       fg(th.warn),
		err:        fg(th.err),
		tabActive:  on(th.pillFg, th.pillBg).Bold(true),
		// The count inside the active tab: the pill, quieter.
		tabActiveDim: on(th.pillDim, th.pillBg),
		tabIdle:      dim,
		ruleActive:   fg(th.accent),
		rule:         fg(th.border),
		cursorBar:    fg(th.accent).Bold(true),
		banner:       fg(th.accent),
		key:          fg(th.text).Bold(true),
		badge:        on(th.badgeFg, th.badgeBg),
		badgeHot:     on(th.pillFg, th.pillBg).Bold(true),
		section:      dim.Bold(true),
		label:        dim,
		selected:     lipgloss.NewStyle(),
		headOK:       on(th.onStatus, th.ok).Bold(true),
		headWarn:     on(th.onStatus, th.warn).Bold(true),
		headErr:      on(th.onStatus, th.err).Bold(true),
		barFull:      fg(th.barFull),
		barEmpty:     fg(th.barEmpty),
	}
	if th.sel != nil {
		s.selected = s.selected.Background(th.sel)
	}
	switch {
	case th.attrsOnly:
		// Meaning by attribute: accents and problems bold, the active tab
		// and hot keys reversed, the border faint.
		s.accent = lipgloss.NewStyle().Bold(true)
		s.accentBold = s.accent
		s.warn = lipgloss.NewStyle().Bold(true)
		s.err = lipgloss.NewStyle().Bold(true)
		s.rule = lipgloss.NewStyle().Faint(true)
		s.ruleActive = lipgloss.NewStyle().Bold(true)
		s.tabActive = lipgloss.NewStyle().Reverse(true).Bold(true)
		s.tabActiveDim = lipgloss.NewStyle().Reverse(true)
		s.badge = lipgloss.NewStyle().Bold(true)
		s.badgeHot = lipgloss.NewStyle().Reverse(true).Bold(true)
		s.section = lipgloss.NewStyle().Bold(true)
		s.headOK = lipgloss.NewStyle().Reverse(true).Bold(true)
		s.headWarn, s.headErr = s.headOK, s.headOK
		s.barEmpty = lipgloss.NewStyle().Faint(true)
	case th.faintDim:
		s.section = lipgloss.NewStyle().Bold(true)
	}
	return s
}

// onSel is st as part of the selected row: on the selection background,
// or reversed without its colour where the theme reverses the selection.
func (s styles) onSel(st lipgloss.Style) lipgloss.Style {
	if s.th.reverseSel {
		return lipgloss.NewStyle().Reverse(true).Bold(st.GetBold())
	}
	return st.Background(s.selected.GetBackground())
}

// keyBadge draws a key as a badge: padded on its background, or bracketed
// in bold where there is no colour.
func (s styles) keyBadge(k string, hot bool) string {
	st := s.badge
	if hot {
		st = s.badgeHot
	}
	if s.th.bracketKeys && !hot {
		return lipgloss.NewStyle().Bold(true).Render("[" + k + "]")
	}
	return st.Render(" " + k + " ")
}

// inputStyles are the text inputs' styles in this theme (the defaults use
// 256-colour greys).
func (s styles) inputStyles() textinput.Styles {
	st := textinput.Styles{
		Focused: textinput.StyleState{Text: s.text, Placeholder: s.faint, Suggestion: s.faint, Prompt: s.accent},
		Blurred: textinput.StyleState{Text: s.dim, Placeholder: s.faint, Suggestion: s.faint, Prompt: s.dim},
	}
	st.Cursor = textinput.DefaultStyles(s.dark).Cursor
	st.Cursor.Color = s.th.accent // nil: the terminal's own cursor colour
	return st
}
