package tui

import (
	"context"
	"errors"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/Andr0id88/dittybag/internal/catalog"
)

// krewPluginsURL is the krew plugin list; there is no per-plugin lookup.
const krewPluginsURL = "https://krew.sigs.k8s.io/plugins/"

// openTimeout bounds how long o waits for the opener; tests shorten it.
var openTimeout = 5 * time.Second

var errNoOpener = errors.New("no way to open a browser")

// openedMsg is the outcome of o.
type openedMsg struct {
	url string
	err error
}

// toolURL is a catalog tool's homepage, else its GitHub releases page.
func toolURL(t catalog.Tool) string {
	switch {
	case t.Homepage != "":
		return t.Homepage
	case t.Repo != "":
		return "https://github.com/" + t.Repo + "/releases"
	}
	return ""
}

// rowURL is what o opens for a row.
func (m Model) rowURL(r row) string {
	switch r.key.kind {
	case kindCLI:
		if t, ok := m.d.Catalog.Get(r.name); ok {
			return toolURL(t)
		}
		return ""
	case kindKrew:
		return krewPluginsURL
	case kindCheck, kindCron:
		return ""
	}
	return r.desc // helm repos and plugins: their URL
}

// copyText is what c copies for a row: a CLI's active binary (the managed
// link, else the system copy), a helm repo's or plugin's URL, else the name.
func (m Model) copyText(r row) string {
	text, _ := m.copyTarget(r)
	return text
}

// copyTarget is what c copies for a row and what that is: "path", "URL"
// or "name". The details pane's keys block names it from here.
func (m Model) copyTarget(r row) (text, what string) {
	switch r.key.kind {
	case kindCLI:
		if m.st == nil {
			return r.name, "name"
		}
		cs := m.st.CLIs[r.name]
		dir := m.d.BinDirAbs
		if dir == "" {
			dir = m.d.BinDir
		}
		switch {
		case cs.Active != nil && dir != "":
			return strings.TrimRight(dir, "/") + "/" + r.name, "path"
		case cs.System != nil && cs.System.Path != "":
			return cs.System.Path, "path"
		}
	case kindRepo, kindPlugin:
		if r.desc != "" {
			return r.desc, "URL"
		}
	}
	return r.name, "name"
}

// copyCmd puts s on the clipboard with OSC 52. The terminal cannot confirm
// it arrived, so the status line shows what was copied.
func (m *Model) copyCmd(s, prefix string) tea.Cmd {
	m.setStatus(prefix+"copied "+s, toneAccent)
	return tea.SetClipboard(s)
}

// copySelected is c.
func (m Model) copySelected() (tea.Model, tea.Cmd) {
	r, ok := m.currentRow()
	if !ok {
		return m, nil
	}
	if r.key.kind == kindCheck || r.key.kind == kindCron {
		return m.healthCopy(r)
	}
	cmd := m.copyCmd(m.copyText(r), "")
	return m, cmd
}

// openSelected is o: open the row's page in the browser without blocking
// the screen. Without an opener the URL is shown and copied instead.
func (m Model) openSelected() (tea.Model, tea.Cmd) {
	r, ok := m.currentRow()
	if !ok {
		return m, nil
	}
	u := m.rowURL(r)
	if u == "" {
		m.setStatus("no web page known for "+r.name, toneDim)
		return m, nil
	}
	open, ctx := m.d.Open, m.ctx
	if open == nil {
		return m, func() tea.Msg { return openedMsg{url: u, err: errNoOpener} }
	}
	m.setStatus("opening "+u+"...", toneDim)
	timeout := openTimeout
	return m, func() tea.Msg {
		ctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		done := make(chan error, 1)
		go func() { done <- open(ctx, u) }()
		select {
		case err := <-done:
			return openedMsg{url: u, err: err}
		case <-ctx.Done():
			return openedMsg{url: u, err: ctx.Err()}
		}
	}
}

// gotOpened reports o: on any failure the URL is copied and shown so it can
// still be opened by hand (over SSH, without a display).
func (m Model) gotOpened(msg openedMsg) (tea.Model, tea.Cmd) {
	if msg.err == nil {
		m.setStatus("opened "+msg.url, toneDim)
		return m, nil
	}
	cmd := m.copyCmd(msg.url, "could not open a browser; ")
	m.tone = toneWarn
	return m, cmd
}
