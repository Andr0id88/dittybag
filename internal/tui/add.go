package tui

import (
	"fmt"
	"net/url"
	"path"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// addForm is the dialog for adding a helm repo (name + URL) or a helm
// plugin (URL; the name comes from the URL).
type addForm struct {
	kind   kind
	labels []string
	fields []textinput.Model
	focus  int
	err    string
}

func (f *addForm) setStyles(s styles) {
	for i := range f.fields {
		f.fields[i].SetStyles(textinput.DefaultStyles(s.dark))
	}
}

func (f *addForm) setWidth(w int) {
	for i := range f.fields {
		f.fields[i].SetWidth(max(10, w-12))
	}
}

func (f *addForm) focusField(i int) tea.Cmd {
	for j := range f.fields {
		f.fields[j].Blur()
	}
	f.focus = i
	return f.fields[i].Focus()
}

func newField(placeholder string) textinput.Model {
	t := textinput.New()
	t.Prompt = ""
	t.Placeholder = placeholder
	t.CharLimit = 512
	return t
}

func (m Model) dialogWidth() int { return max(20, min(72, m.width-4)) }

func (m Model) openAdd() (tea.Model, tea.Cmd) {
	f := addForm{kind: kindRepo}
	if m.tab == tabPlugins {
		f.kind = kindPlugin
		f.labels = []string{"URL"}
		f.fields = []textinput.Model{newField("https://github.com/databus23/helm-diff")}
	} else {
		f.labels = []string{"Name", "URL"}
		f.fields = []textinput.Model{newField("jetstack"), newField("https://charts.jetstack.io")}
	}
	f.setStyles(m.sty)
	f.setWidth(m.dialogWidth())
	m.add = f
	m.mode = modeAdd
	return m, m.add.focusField(0)
}

// pluginName derives a helm plugin's name from its URL: the last path
// element without a .git suffix or helm- prefix.
func pluginName(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	base := path.Base(strings.TrimRight(u.Path, "/"))
	if base == "." || base == "/" {
		return ""
	}
	return strings.TrimPrefix(strings.TrimSuffix(base, ".git"), "helm-")
}

func hasHost(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Hostname() != ""
}

// values returns the name and URL typed so far.
func (f addForm) values() (name, u string) {
	if f.kind == kindPlugin {
		u = strings.TrimSpace(f.fields[0].Value())
		return pluginName(u), u
	}
	return strings.TrimSpace(f.fields[0].Value()), strings.TrimSpace(f.fields[1].Value())
}

// validate returns an error for input that cannot be added and a warning
// for input that can.
func (m Model) validate() (errMsg, warn string) {
	name, u := m.add.values()
	what := "repo"
	if m.add.kind == kindPlugin {
		what = "plugin"
	}
	switch {
	case m.add.kind == kindRepo && name == "":
		return "a name is required", ""
	case m.add.kind == kindRepo && strings.ContainsAny(name, " \t/"):
		return "the name cannot contain spaces or slashes", ""
	case !strings.HasPrefix(u, "https://") && !strings.HasPrefix(u, "http://"):
		return "the URL must start with https://", ""
	case !hasHost(u):
		return "the URL needs a host, like https://charts.example.com", ""
	case m.add.kind == kindPlugin && name == "":
		return "cannot work out a plugin name from that URL", ""
	}
	for _, r := range m.rows(map[kind]int{kindRepo: tabRepos, kindPlugin: tabPlugins}[m.add.kind]) {
		if r.name == name {
			return fmt.Sprintf("a %s named %s is already in the list", what, name), ""
		}
	}
	if strings.HasPrefix(u, "http://") {
		return "", "http:// is not encrypted; prefer https:// if the server offers it"
	}
	return "", ""
}

func (m Model) updateAdd(msg tea.Msg) (tea.Model, tea.Cmd) {
	f := &m.add
	if k, ok := msg.(tea.KeyPressMsg); ok {
		switch k.String() {
		case "esc":
			m.mode = modeBrowse
			return m, nil
		case "tab", "down":
			return m, f.focusField((f.focus + 1) % len(f.fields))
		case "shift+tab", "up":
			return m, f.focusField((f.focus + len(f.fields) - 1) % len(f.fields))
		case "enter":
			if f.focus < len(f.fields)-1 {
				return m, f.focusField(f.focus + 1)
			}
			return m.submitAdd()
		}
	}
	var cmd tea.Cmd
	f.fields[f.focus], cmd = f.fields[f.focus].Update(msg)
	if _, ok := msg.(tea.KeyPressMsg); ok {
		f.err = "" // typing clears it; cursor blinks must not
	}
	return m, cmd
}

func (m Model) submitAdd() (tea.Model, tea.Cmd) {
	if e, _ := m.validate(); e != "" {
		m.add.err = e
		return m, nil
	}
	name, u := m.add.values()
	k := itemKey{m.add.kind, name}
	if k.kind == kindRepo {
		m.stash.repos[name] = u
	} else {
		m.stash.plugins[name] = u
	}
	m.status = ""
	m.tick(k)
	what := map[kind]string{kindRepo: "helm repo", kindPlugin: "helm plugin"}[k.kind]
	msg := fmt.Sprintf("added %s %s", what, name)
	if m.status != "" {
		msg += "; " + m.status
	}
	m.setStatus(msg, toneAccent)
	m.mode = modeBrowse
	m.filter[m.tab] = ""
	for i, r := range m.visibleRows() {
		if r.key == k {
			m.cursor[m.tab] = i
		}
	}
	m.scroll()
	return m.checkTicked()
}

// addLines draws the dialog inside a rounded box.
func (m Model) addLines() []string {
	s := m.sty
	f := m.add
	title := "Add a helm repo"
	if f.kind == kindPlugin {
		title = "Add a helm plugin"
	}
	inner := []string{s.bold.Render(title), ""}
	for i, l := range f.labels {
		label := s.dim.Render(pad(l, 6))
		if i == f.focus {
			label = s.accentBold.Render(pad(l, 6))
		}
		inner = append(inner, label+"  "+f.fields[i].View())
	}
	name, _ := f.values()
	if f.kind == kindPlugin && name != "" {
		inner = append(inner, s.dim.Render(pad("Name", 6)+"  "+name))
	}
	inner = append(inner, "")
	_, warn := m.validate()
	switch {
	case f.err != "":
		inner = append(inner, s.err.Render(f.err))
	case warn != "":
		inner = append(inner, s.warn.Render(warn))
	default:
		inner = append(inner, "")
	}
	inner = append(inner, s.faint.Render("enter add · tab next field · esc cancel"))
	w := m.dialogWidth()
	for i, l := range inner {
		inner[i] = lipgloss.NewStyle().MaxWidth(w - 4).Render(l)
	}
	box := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(s.accent.GetForeground()).
		Padding(0, 1).Width(w).Render(strings.Join(inner, "\n"))
	out := []string{""}
	for _, l := range strings.Split(box, "\n") {
		out = append(out, "  "+l)
	}
	return out
}
