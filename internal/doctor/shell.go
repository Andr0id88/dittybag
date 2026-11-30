package doctor

import (
	"bufio"
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
)

// supportedShell reports whether the completions check knows the shell.
func supportedShell(s string) bool { return s == "zsh" || s == "bash" }

// checkedShells are the shells whose setup the completions check reads,
// the one a fix is written for first. The login shell comes first: $SHELL
// can name another shell where a tool started the session (an editor, a
// container), while new terminals start the login shell. A $SHELL that
// differs is read too, so completions set up in either count. Without a
// login shell entry, $SHELL alone; on macOS, where kgear reads no user
// database, zsh (the default since 10.15). fish and unknown shells are not
// checked.
func checkedShells(d Deps) []string {
	env := filepath.Base(d.Getenv("SHELL"))
	if env == "fish" {
		return nil
	}
	goos := d.GOOS
	if goos == "" {
		goos = runtime.GOOS
	}
	login := ""
	if goos != "darwin" { // macOS keeps users out of /etc/passwd
		login = loginShell(d)
	}
	var out []string
	if supportedShell(login) {
		out = append(out, login)
	} else if login == "fish" {
		return nil
	}
	if supportedShell(env) && !slices.Contains(out, env) {
		out = append(out, env)
	}
	if len(out) == 0 && goos == "darwin" {
		out = append(out, "zsh")
	}
	// No passwd entry (SSSD, LDAP) can hide a zsh login: a zsh setup on
	// disk is read as well. Reading more only removes false warnings.
	if len(out) > 0 && !slices.Contains(out, "zsh") && hasZshrc(d) {
		out = append(out, "zsh")
	}
	return out
}

// zdotdir is ZDOTDIR from the environment, else a literal one set in
// ~/.zshenv, else "".
func zdotdir(d Deps) string {
	if z := d.Getenv("ZDOTDIR"); z != "" {
		return z
	}
	return zdotdirFrom(filepath.Join(d.P.Home, ".zshenv"), d.P.Home)
}

// hasZshrc reports whether $ZDOTDIR/.zshrc or ~/.zshrc exists.
func hasZshrc(d Deps) bool {
	for _, dir := range []string{zdotdir(d), d.P.Home} {
		if dir == "" {
			continue
		}
		if _, err := os.Stat(filepath.Join(dir, ".zshrc")); err == nil {
			return true
		}
	}
	return false
}

// loginShell is the base name of the user's login shell from /etc/passwd
// (the entry of $USER, else the one whose home is the home dir); "" when
// there is none to read. Only the file is read: nothing is run.
func loginShell(d Deps) string {
	b, err := os.ReadFile(systemPath(d, "/etc/passwd"))
	if err != nil {
		return ""
	}
	user := d.Getenv("USER")
	if user == "" {
		user = d.Getenv("LOGNAME")
	}
	byHome := ""
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Split(line, ":")
		if len(f) < 7 {
			continue
		}
		switch {
		case user != "" && f[0] == user:
			return filepath.Base(f[6])
		case byHome == "" && d.P.Home != "" && filepath.Clean(f[5]) == filepath.Clean(d.P.Home):
			byHome = filepath.Base(f[6])
		}
	}
	if user != "" {
		return "" // $USER has no entry: the home dir is no better guess
	}
	return byHome
}

func systemPath(d Deps, p string) string {
	if d.SystemRoot == "" {
		return p
	}
	return filepath.Join(d.SystemRoot, p)
}

// tildeHome shows p under the home dir as ~/...
func tildeHome(d Deps, p string) string {
	if d.P.Home != "" && strings.HasPrefix(p, d.P.Home+string(filepath.Separator)) {
		return "~" + strings.TrimPrefix(p, d.P.Home)
	}
	return p
}

// shellSetup is what one shell's startup files say about completions.
type shellSetup struct {
	shell string
	rc    string   // the interactive startup file a fix goes in (symlinks resolved)
	lines []string // non-comment lines of every file read
	dirs  []string // directories that hold completion files (_tool, or tool for bash)
	// prefix is the completion file name prefix: "_" for zsh, "" for bash.
	prefix string
}

// readSetup reads a shell's startup files, each once (symlinks followed),
// and the files they source by a literal path, one level deep. A missing
// file is skipped; one that cannot be read is an error.
func readSetup(d Deps, shell string) (shellSetup, error) {
	home := d.P.Home
	su := shellSetup{shell: shell}
	var files []string
	switch shell {
	case "zsh":
		su.prefix = "_"
		zdot := zdotdir(d)
		files = []string{filepath.Join(home, ".zshenv")}
		if zdot != "" {
			files = append(files, filepath.Join(zdot, ".zshenv"), filepath.Join(zdot, ".zshrc"))
		}
		files = append(files, filepath.Join(home, ".zshrc"))
		su.rc = filepath.Join(home, ".zshrc")
		if zdot != "" {
			su.rc = filepath.Join(zdot, ".zshrc")
		}
		su.dirs = []string{filepath.Join(home, ".oh-my-zsh", "completions")}
		d.Getenv = withZdotdir(d.Getenv, zdot)
	case "bash":
		files = []string{filepath.Join(home, ".bashrc"), filepath.Join(home, ".bash_profile"), filepath.Join(home, ".profile")}
		su.rc = filepath.Join(home, ".bashrc")
		data := d.Getenv("XDG_DATA_HOME")
		if !filepath.IsAbs(data) {
			data = filepath.Join(home, ".local", "share")
		}
		su.dirs = []string{
			filepath.Join(data, "bash-completion", "completions"),
			systemPath(d, "/etc/bash_completion.d"),
			systemPath(d, "/usr/share/bash-completion/completions"),
		}
	}
	// su.rc stays the path zsh or bash reads, links unresolved: a fix
	// names that file, not a dotfiles repo it may point into.
	seen := map[string]bool{}
	read := func(p string) ([]string, error) {
		real, err := filepath.EvalSymlinks(p)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		if err != nil {
			return nil, err // the error names the path
		}
		if seen[real] {
			return nil, nil
		}
		seen[real] = true
		b, err := os.ReadFile(real)
		if err != nil {
			return nil, err // the error names the path
		}
		return codeLines(b), nil
	}
	var sourced []string
	for _, f := range files {
		ls, err := read(f)
		if err != nil {
			return su, err
		}
		su.lines = append(su.lines, ls...)
		for _, l := range ls {
			if p, ok := sourcedPath(l, d, home); ok {
				sourced = append(sourced, p)
			}
		}
	}
	for _, f := range sourced { // one level only
		ls, err := read(f)
		if err != nil {
			return su, err
		}
		su.lines = append(su.lines, ls...)
	}
	if shell == "zsh" {
		su.dirs = append(su.dirs, fpathDirs(su.lines, d, home)...)
	}
	return su, nil
}

// withZdotdir is getenv with ZDOTDIR set to zdot when the environment
// has none.
func withZdotdir(getenv func(string) string, zdot string) func(string) string {
	return func(k string) string {
		if v := getenv(k); v != "" || k != "ZDOTDIR" {
			return v
		}
		return zdot
	}
}

// codeLines are the lines of a shell file without comments and blanks,
// trimmed.
func codeLines(b []byte) []string {
	var out []string
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	for sc.Scan() {
		l := strings.TrimSpace(sc.Text())
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		out = append(out, l)
	}
	return out
}

var zdotdirRE = regexp.MustCompile(`^(?:export\s+)?ZDOTDIR=(\S+)`)

// zdotdirFrom is the ZDOTDIR a ~/.zshenv sets to a literal path, or "".
func zdotdirFrom(zshenv, home string) string {
	b, err := os.ReadFile(zshenv)
	if err != nil {
		return ""
	}
	for _, l := range codeLines(b) {
		if m := zdotdirRE.FindStringSubmatch(l); m != nil {
			if p, ok := expandPath(m[1], func(string) string { return "" }, home); ok {
				return p
			}
		}
	}
	return ""
}

// expandPath expands a literal path: quotes, a leading ~, $HOME and
// $ZDOTDIR (braced or not). Anything else that varies ($other, globs,
// command substitution) makes it not literal.
func expandPath(p string, getenv func(string) string, home string) (string, bool) {
	p = strings.Trim(p, `"'`)
	if p == "~" || strings.HasPrefix(p, "~/") {
		p = home + p[1:]
	}
	for _, v := range []string{"HOME", "ZDOTDIR"} {
		val := home
		if v == "ZDOTDIR" {
			val = getenv("ZDOTDIR")
		}
		for _, form := range []string{"${" + v + "}", "$" + v} {
			if strings.Contains(p, form) {
				if val == "" {
					return "", false
				}
				p = strings.ReplaceAll(p, form, val)
			}
		}
	}
	if p == "" || strings.ContainsAny(p, "$*?[`(") || !filepath.IsAbs(p) {
		return "", false
	}
	return filepath.Clean(p), true
}

var sourceRE = regexp.MustCompile(`(?:^|&&|\|\||;|then)\s*(?:source|\.)\s+("[^"]+"|'[^']+'|[^\s;&|)]+)`)

// sourcedPath is the literal file a line sources, if any.
func sourcedPath(line string, d Deps, home string) (string, bool) {
	m := sourceRE.FindStringSubmatch(line)
	if m == nil {
		return "", false
	}
	return expandPath(m[1], d.Getenv, home)
}

var fpathRE = regexp.MustCompile(`\bfpath\+?=\(?([^)]*)\)?`)

// fpathDirs are the literal directories the lines add to zsh's fpath.
func fpathDirs(lines []string, d Deps, home string) []string {
	var out []string
	for _, l := range lines {
		m := fpathRE.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		for _, f := range strings.Fields(m[1]) {
			if p, ok := expandPath(f, d.Getenv, home); ok {
				out = append(out, p)
			}
		}
	}
	return out
}

// pluginManagers are the zsh plugin managers whose lines name plugins.
var pluginManagers = []string{"antigen", "antidote", "antibody", "zinit", "zplug", "zgen", "zgenom", "zi "}

// has reports whether the setup loads completions for tool: a line that
// runs `tool completion`, a compdef or helper line naming the tool and
// completions, a plugin named after it, or a completion file for it.
func (su shellSetup) has(tool string) bool {
	word := regexp.MustCompile(`(^|[^A-Za-z0-9_.-])` + regexp.QuoteMeta(tool) + `($|[^A-Za-z0-9_-])`)
	inPlugins := false
	for _, l := range su.lines {
		if strings.Contains(l, tool+" completion") {
			return true
		}
		named := word.MatchString(l)
		// plugins=( ... ) may span lines.
		if strings.HasPrefix(l, "plugins=(") {
			inPlugins = true
		}
		if inPlugins {
			if named {
				return true
			}
			if strings.Contains(l, ")") {
				inPlugins = false
			}
			continue
		}
		if !named {
			continue
		}
		if strings.Contains(l, "compdef") || strings.Contains(l, "completion") {
			return true
		}
		for _, pm := range pluginManagers {
			if strings.HasPrefix(l, pm) {
				return true
			}
		}
	}
	for _, dir := range su.dirs {
		if _, err := os.Stat(filepath.Join(dir, su.prefix+tool)); err == nil {
			return true
		}
	}
	return false
}
