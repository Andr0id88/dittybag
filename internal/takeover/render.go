package takeover

import (
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// width is where long commands wrap with a backslash continuation.
const width = 80

// Headings of the printed groups.
const (
	headManual   = "Manual installs"
	headPackages = "Package-managed copies"
	headUnknown  = "Could not tell who installed these; check before removing:"
	headOptional = "Optional: older copies that no longer shadow kgear (only needed if nothing else uses them)"
)

// Render prints the plan as a block the user can copy into a shell: comment
// lines explain, every other line is a command. Plain text, no colour. A
// copy whose owner is unknown, or whose path holds control characters,
// only ever appears in comments.
func Render(p Plan) string {
	if p.Empty() {
		return fmt.Sprintf("Nothing to take over: every managed tool already resolves to %s.\n", safe(p.Bin))
	}
	var manual, pkgs, unknown, optional []Copy
	for _, c := range p.Copies {
		switch {
		case c.Unknown || hasControl(c.Path):
			unknown = append(unknown, c)
		case !c.Shadowing:
			optional = append(optional, c)
		case c.Owner.Remove == "":
			manual = append(manual, c)
		default:
			pkgs = append(pkgs, c)
		}
	}
	type step struct {
		head  string
		lines []string
	}
	var steps []step
	add := func(head string, lines []string) {
		if len(lines) > 0 {
			steps = append(steps, step{head, lines})
		}
	}
	add(headManual, p.rmLines(manual))
	add(headPackages, packageLines(pkgs))
	add(headUnknown, p.commentedLines(unknown))
	add(headOptional, append(p.rmLines(optional), packageLines(optional)...))
	if p.PathStep != nil {
		lines := p.pathLines()
		add(lines[0], lines[1:])
	}

	var b strings.Builder
	switch {
	case p.Removable() > 0:
		b.WriteString("# kgear manages these now; remove the old copies so they stop shadowing it.\n")
	case p.Shadowing() > 0:
		b.WriteString("# kgear manages these now, but could not tell who installed the old copies:\n")
	case len(p.Copies) > 0:
		b.WriteString("# kgear manages these now; older copies are left over.\n")
	case p.PathStep != nil:
		b.WriteString("# kgear manages these now; put its bin dir on PATH so they are found.\n")
	}
	for _, r := range p.Unreadable {
		fmt.Fprintf(&b, "# could not read %s: %s; copies there are not listed\n", safe(r.Dir), safe(r.Err.Error()))
	}
	for i, s := range steps {
		fmt.Fprintf(&b, "\n# %d. %s\n", i+1, s.head)
		for _, l := range s.lines {
			b.WriteString(strings.TrimSuffix(l, "\n") + "\n")
		}
	}
	if p.Removable() > 0 {
		b.WriteString("\n# Afterwards, `kgear doctor` should show no shadowed binaries.\n")
	}
	return b.String()
}

// Block keeps the readable explanation separate from pasteable shell commands.
type Block struct {
	Text     string
	Commands string
	Complete bool // no copies, PATH work or failed reads remain
}

// RenderBlock copies only live commands from the renderer. Unknown owners stay
// commented out; a no-op message is never offered as a shell command.
func RenderBlock(p Plan) Block {
	b := Block{Text: Render(p), Complete: p.Empty()}
	if p.Empty() {
		return b
	}
	var commands []string
	for _, line := range strings.Split(b.Text, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed != "" && !strings.HasPrefix(trimmed, "#") {
			commands = append(commands, line)
		}
	}
	if len(commands) > 0 {
		b.Commands = strings.Join(commands, "\n") + "\n"
	}
	return b
}

// rmLines removes the copies no package manager owns: rm for files the
// user may delete, sudo rm for the rest.
func (p Plan) rmLines(copies []Copy) []string {
	var mine, sys []string
	for _, c := range copies {
		if c.Owner.Remove != "" {
			continue
		}
		if p.own(c.Path) {
			mine = append(mine, quote(c.Path))
		} else {
			sys = append(sys, quote(c.Path))
		}
	}
	var out []string
	if len(mine) > 0 {
		out = append(out, wrapCommand("rm", mine))
	}
	if len(sys) > 0 {
		out = append(out, wrapCommand("sudo rm", sys))
	}
	return out
}

// commentedLines shows the command for each copy, commented out.
func (p Plan) commentedLines(copies []Copy) []string {
	var out []string
	for _, c := range copies {
		cmd := "sudo rm"
		if p.own(c.Path) {
			cmd = "rm"
		}
		line := "# " + cmd + " " + safeQuote(c.Path)
		if c.Reason != "" {
			line += "   (owner check: " + safe(c.Reason) + ")"
		} else if hasControl(c.Path) {
			line += "   (owner check: path has control characters)"
		}
		out = append(out, line)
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

// packageLines is one command per package manager, packages deduplicated,
// each package preceded by the files it owns and, when it is named
// differently from the binary, a warning that it holds more.
func packageLines(copies []Copy) []string {
	type pkg struct {
		files []string
		bins  []string
	}
	byCmd := map[string]map[string]*pkg{}
	for _, c := range copies {
		if c.Owner.Remove == "" {
			continue
		}
		if byCmd[c.Owner.Remove] == nil {
			byCmd[c.Owner.Remove] = map[string]*pkg{}
		}
		k := byCmd[c.Owner.Remove][c.Owner.Package]
		if k == nil {
			k = &pkg{}
			byCmd[c.Owner.Remove][c.Owner.Package] = k
		}
		k.files = append(k.files, safe(c.Path))
		if !slices.Contains(k.bins, c.Bin) {
			k.bins = append(k.bins, c.Bin)
		}
	}
	var out []string
	for _, cmd := range sortedKeys(byCmd) {
		pkgs := byCmd[cmd]
		names := sortedKeys(pkgs)
		for _, n := range names {
			out = append(out, fmt.Sprintf("# %s: %s", n, strings.Join(pkgs[n].files, ", ")))
			for _, b := range pkgs[n].bins {
				if b != n {
					out = append(out, fmt.Sprintf("# note: removing %s removes more than %s", n, b))
				}
			}
		}
		if cmd == RpmOstreeRemove {
			out = append(out,
				"# if a package is part of the base image, use: rpm-ostree override remove "+strings.Join(quoteAll(names), " "),
				"# rpm-ostree applies this to a new deployment: reboot afterwards")
		}
		out = append(out, wrapCommand(cmd, quoteAll(names)))
	}
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// pathLines is the PATH step: heading, why, and the line for the shell.
func (p Plan) pathLines() []string {
	st := p.PathStep
	bin := safe(p.Bin)
	out := []string{fmt.Sprintf("Put %s first on PATH", bin)}
	if st.NotOnPath {
		out[0] = fmt.Sprintf("Put %s on PATH", bin)
	}
	switch {
	case st.NotOnPath && len(st.Missing) > 0:
		out = append(out, fmt.Sprintf("# %s is not on PATH, so %s would not be found.", bin, strings.Join(st.Missing, ", ")))
	case st.NotOnPath:
		out = append(out, fmt.Sprintf("# %s is not on PATH.", bin))
	case len(st.Missing) > 0:
		out = append(out, fmt.Sprintf("# %s would not be found.", strings.Join(st.Missing, ", ")))
	}
	for _, e := range st.Elsewhere {
		why := ""
		if e.Unknown {
			why = " (owner unknown, so not removed above)"
		}
		out = append(out, fmt.Sprintf("# %s would still resolve to %s%s.", e.Bin, safe(e.Path), why))
	}
	if hasControl(p.Bin) {
		return append(out, "# the bin dir name holds control characters; add it to PATH by hand")
	}
	if filepath.Base(p.Shell) == "fish" {
		return append(out, "fish_add_path -m "+singleQuote(p.Bin))
	}
	line := fmt.Sprintf(`export PATH="%s:$PATH"`, p.displayBin())
	out = append(out, "# skip if you already added it", fmt.Sprintf("echo %s >> %s", singleQuote(line), p.rcFile()))
	return append(out, "# then open a new shell")
}

// displayBin is the bin dir for a double-quoted shell string: a leading
// home dir is written as $HOME and the rest escaped.
func (p Plan) displayBin() string {
	home := filepath.Clean(p.Home)
	if p.Home != "" && (p.Bin == home || strings.HasPrefix(p.Bin, home+string(filepath.Separator))) {
		return "$HOME" + dquoteEscape(strings.TrimPrefix(p.Bin, home))
	}
	return dquoteEscape(p.Bin)
}

var dquote = strings.NewReplacer(`\`, `\\`, `"`, `\"`, `$`, `\$`, "`", "\\`")

// dquoteEscape escapes s for the inside of a double-quoted shell string.
func dquoteEscape(s string) string { return dquote.Replace(s) }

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

// safe is s for a comment line: Go-quoted when it holds control
// characters, so a newline in a file name can never start a live line.
func safe(s string) string {
	if hasControl(s) {
		return strconv.Quote(s)
	}
	return s
}

// safeQuote is quote for a comment line.
func safeQuote(s string) string {
	if hasControl(s) {
		return strconv.Quote(s)
	}
	return quote(s)
}
