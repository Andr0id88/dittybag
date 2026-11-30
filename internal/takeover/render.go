package takeover

import (
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
)

// width is where long commands wrap with a backslash continuation.
const width = 80

// Render prints the plan as a block the user can copy into a shell: comment
// lines explain, every other line is a command. Plain text, no colour.
func Render(p Plan) string {
	if p.Empty() {
		return fmt.Sprintf("Nothing to take over: every managed tool already resolves to %s.\n", p.Bin)
	}
	var steps [][]string // each step's lines, first one the heading text
	if manual := p.manualStep(); manual != nil {
		steps = append(steps, append([]string{"Manual installs"}, manual...))
	}
	if pkgs := p.packageStep(); pkgs != nil {
		steps = append(steps, append([]string{"Package-managed copies"}, pkgs...))
	}
	if p.PathStep != nil {
		steps = append(steps, p.pathLines())
	}
	var b strings.Builder
	if len(p.Copies) > 0 {
		b.WriteString("# dittybag manages these now; remove the old copies so they stop shadowing it.\n")
	} else {
		b.WriteString("# dittybag manages these now; put its bin dir on PATH so they are found.\n")
	}
	for i, s := range steps {
		fmt.Fprintf(&b, "\n# %d. %s\n", i+1, s[0])
		for _, l := range s[1:] {
			b.WriteString(l)
			if !strings.HasSuffix(l, "\n") {
				b.WriteString("\n")
			}
		}
	}
	if len(p.Copies) > 0 {
		b.WriteString("\n# Afterwards, `dittybag doctor` should show no shadowed binaries.\n")
	}
	return b.String()
}

// manualStep removes files no package manager owns: rm for the user's own
// files, sudo rm for the rest.
func (p Plan) manualStep() []string {
	var notes, mine, sys []string
	for _, c := range p.Copies {
		if c.Owner.Remove != "" {
			continue
		}
		if c.Unknown {
			notes = append(notes, fmt.Sprintf("# could not determine owner of %s; check before removing", c.Path))
		}
		if p.own(c.Path) {
			mine = append(mine, c.Path)
		} else {
			sys = append(sys, c.Path)
		}
	}
	if len(mine)+len(sys) == 0 {
		return nil
	}
	out := notes
	if len(mine) > 0 {
		out = append(out, wrapCommand("rm", quoteAll(mine)))
	}
	if len(sys) > 0 {
		out = append(out, wrapCommand("sudo rm", quoteAll(sys)))
	}
	return out
}

// own reports whether the user can delete path without sudo.
func (p Plan) own(path string) bool {
	if p.Home != "" && strings.HasPrefix(path, filepath.Clean(p.Home)+string(filepath.Separator)) {
		return true
	}
	return p.Writable != nil && p.Writable(filepath.Dir(path))
}

// packageStep is one command per package manager, packages deduplicated.
func (p Plan) packageStep() []string {
	byCmd := map[string][]string{}
	for _, c := range p.Copies {
		if c.Owner.Remove == "" {
			continue
		}
		if !slices.Contains(byCmd[c.Owner.Remove], c.Owner.Package) {
			byCmd[c.Owner.Remove] = append(byCmd[c.Owner.Remove], c.Owner.Package)
		}
	}
	if len(byCmd) == 0 {
		return nil
	}
	cmds := make([]string, 0, len(byCmd))
	for c := range byCmd {
		cmds = append(cmds, c)
	}
	sort.Strings(cmds)
	var out []string
	for _, c := range cmds {
		pkgs := byCmd[c]
		sort.Strings(pkgs)
		out = append(out, wrapCommand(c, quoteAll(pkgs)))
	}
	return out
}

// pathLines is the PATH step: heading, why, and the line for the shell.
func (p Plan) pathLines() []string {
	st := p.PathStep
	out := []string{fmt.Sprintf("Put %s first on PATH", p.Bin)}
	if st.NotOnPath {
		out[0] = fmt.Sprintf("Put %s on PATH", p.Bin)
	}
	switch {
	case st.NotOnPath && len(st.Missing) > 0:
		out = append(out, fmt.Sprintf("# %s is not on PATH, so %s would not be found.", p.Bin, strings.Join(st.Missing, ", ")))
	case st.NotOnPath:
		out = append(out, fmt.Sprintf("# %s is not on PATH.", p.Bin))
	case len(st.Missing) > 0:
		out = append(out, fmt.Sprintf("# %s would not be found.", strings.Join(st.Missing, ", ")))
	}
	for _, e := range st.Elsewhere {
		out = append(out, "# "+e+".")
	}
	if filepath.Base(p.Shell) == "fish" {
		return append(out, "fish_add_path -m "+singleQuote(p.Bin))
	}
	line := fmt.Sprintf(`export PATH="%s:$PATH"`, p.displayBin())
	out = append(out, fmt.Sprintf("echo %s >> %s", singleQuote(line), p.rcFile()))
	return append(out, "# then open a new shell")
}

// displayBin is the bin dir with a leading home dir written as $HOME.
func (p Plan) displayBin() string {
	home := filepath.Clean(p.Home)
	if p.Home != "" && (p.Bin == home || strings.HasPrefix(p.Bin, home+string(filepath.Separator))) {
		return "$HOME" + strings.TrimPrefix(p.Bin, home)
	}
	return p.Bin
}

// rcFile is the startup file of the user's shell.
func (p Plan) rcFile() string {
	switch filepath.Base(p.Shell) {
	case "zsh":
		return "~/.zshrc"
	case "bash":
		if p.GOOS == "darwin" {
			return "~/.bash_profile" // Terminal.app starts login shells
		}
		return "~/.bashrc"
	}
	return "~/.profile"
}

// wrapCommand joins cmd and args, wrapping before the width with a
// backslash continuation; continuation lines line up under the first arg.
func wrapCommand(cmd string, args []string) string {
	indent := strings.Repeat(" ", len(cmd)+1)
	var b strings.Builder
	line := cmd
	for i, a := range args {
		if i > 0 && len(line)+1+len(a)+2 > width {
			b.WriteString(line + " \\\n")
			line = indent + a
			continue
		}
		line += " " + a
	}
	b.WriteString(line + "\n")
	return b.String()
}

var plainWord = regexp.MustCompile(`^[A-Za-z0-9_./@+:,=-]+$`)

// quote single-quotes s when a shell would otherwise split or expand it.
func quote(s string) string {
	if plainWord.MatchString(s) {
		return s
	}
	return singleQuote(s)
}

func singleQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func quoteAll(ss []string) []string {
	out := make([]string, len(ss))
	for i, s := range ss {
		out[i] = quote(s)
	}
	return out
}
