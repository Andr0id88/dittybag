// Package doctor diagnoses a kgear workstation. It is read-only: it
// reports problems with a one-line fix and never repairs anything. A read
// that fails is UNREACHABLE, never OK.
package doctor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Andr0id88/kgear/internal/apply"
	"github.com/Andr0id88/kgear/internal/catalog"
	"github.com/Andr0id88/kgear/internal/config"
	"github.com/Andr0id88/kgear/internal/paths"
	"github.com/Andr0id88/kgear/internal/runner"
	"github.com/Andr0id88/kgear/internal/store"
)

// Status is the outcome of one check.
type Status string

// The possible statuses.
const (
	OK          Status = "OK"
	WARN        Status = "WARN"
	FAIL        Status = "FAIL"
	UNREACHABLE Status = "UNREACHABLE"
)

// Check is one finding.
type Check struct {
	Name        string
	Status      Status
	Detail, Fix string
}

// Deps is everything the checks read.
type Deps struct {
	P       paths.Paths
	Getenv  func(string) string
	Store   store.Store
	Catalog *catalog.Catalog
	Config  *config.Config
	R       runner.Runner
	// Cron returns kgear's crontab line, "" when there is none.
	Cron    func() (line string, err error)
	Summary func() (*apply.Summary, error)
	Now     func() time.Time
	// Kubectl and Talosctl are the binaries to query; "" omits the check.
	Kubectl, Talosctl string
	// ConfigErr is why the config could not be loaded; Config is then nil
	// and the checks that need it are skipped.
	ConfigErr error
	// Scope picks the checks to run; the zero value runs them all.
	Scope Scope
	// SystemRoot is prefixed to the system files the checks read
	// (/etc/passwd, the packaged bash completions); "" is /.
	SystemRoot string
	// GOOS is the operating system; "" is runtime.GOOS.
	GOOS string
}

// Scope selects checks by whether they ask a cluster.
type Scope int

const (
	// All runs every check, as `kgear doctor` does.
	All Scope = iota
	// Local runs the checks that only read this machine.
	Local
	// Cluster runs only the checks that ask a cluster (kube-skew,
	// talos-skew).
	Cluster
)

// clusterChecks are the checks that ask a cluster.
var clusterChecks = map[string]bool{"kube-skew": true, "talos-skew": true}

// IsCluster reports whether the named check asks a cluster.
func IsCluster(name string) bool { return clusterChecks[name] }

const (
	staleAfter  = 7 * 24 * time.Hour
	queryTimout = 8 * time.Second
)

// Run executes every check. Checks are independent: one that panics is
// reported UNREACHABLE and the others still run.
func Run(ctx context.Context, d Deps) []Check {
	if d.Now == nil {
		d.Now = time.Now
	}
	type step struct {
		name string
		fn   func(context.Context, Deps) []Check
	}
	steps := []step{
		{"path-bin", pathBin}, {"path-krew", pathKrew}, {"shadowed", shadowed},
		{"old-versioned", oldVersioned}, {"completions", completions}, {"cron", cronCheck},
		{"last-sync", lastSync}, {"unmanaged", unmanaged}, {"kube-skew", kubeSkew},
		{"talos-skew", talosSkew},
	}
	var out []Check
	switch {
	case d.Scope == Cluster:
	case d.ConfigErr != nil || d.Config == nil:
		out = append(out, configCheck(d))
	default:
		out = append(out, Check{Name: "config", Status: OK, Detail: "config loaded"})
	}
	needsConfig := map[string]bool{
		"shadowed": true, "old-versioned": true, "completions": true, "unmanaged": true, "talos-skew": true,
	}
	for _, s := range steps {
		if d.Config == nil && needsConfig[s.name] {
			continue
		}
		if (d.Scope == Local && clusterChecks[s.name]) || (d.Scope == Cluster && !clusterChecks[s.name]) {
			continue
		}
		out = append(out, safely(ctx, d, s.name, s.fn)...)
	}
	return out
}

func configCheck(d Deps) Check {
	err := d.ConfigErr
	if err == nil {
		err = errors.New("no config loaded")
	}
	c := Check{Name: "config", Status: FAIL, Detail: err.Error()}
	if errors.Is(err, fs.ErrNotExist) {
		c.Fix = "run kgear to choose your tools"
	} else {
		c.Fix = "fix the config file named above"
	}
	return c
}

func safely(ctx context.Context, d Deps, name string, fn func(context.Context, Deps) []Check) (res []Check) {
	defer func() {
		if r := recover(); r != nil {
			res = []Check{{Name: name, Status: UNREACHABLE, Detail: fmt.Sprintf("check crashed: %v", r)}}
		}
	}()
	return fn(ctx, d)
}

func pathDirs(d Deps) []string { return filepath.SplitList(d.Getenv("PATH")) }

func onPath(d Deps, dir string) bool {
	dir = filepath.Clean(dir)
	for _, p := range pathDirs(d) {
		if p != "" && filepath.Clean(p) == dir {
			return true
		}
	}
	return false
}

// rcFile names the startup file of the user's shell for display.
func rcFile(d Deps) string {
	switch filepath.Base(d.Getenv("SHELL")) {
	case "zsh":
		return "~/.zshrc"
	case "bash":
		return "~/.bashrc"
	}
	return "~/.profile"
}

func displayDir(d Deps, dir string) string {
	if d.P.Home != "" && (dir == d.P.Home || strings.HasPrefix(dir, d.P.Home+string(filepath.Separator))) {
		return "$HOME" + strings.TrimPrefix(dir, d.P.Home)
	}
	return dir
}

func pathCheck(d Deps, name, dir string) []Check {
	if onPath(d, dir) {
		return []Check{{Name: name, Status: OK, Detail: dir + " is on PATH"}}
	}
	return []Check{{
		Name: name, Status: FAIL, Detail: dir + " is not on PATH",
		Fix: fmt.Sprintf(`add to %s: export PATH="%s:$PATH"`, rcFile(d), displayDir(d, dir)),
	}}
}

func pathBin(_ context.Context, d Deps) []Check { return pathCheck(d, "path-bin", d.P.Bin) }

func pathKrew(_ context.Context, d Deps) []Check {
	bin := filepath.Join(d.P.KrewRoot, "bin")
	if d.Config == nil || (!d.Config.Krew.Enabled && len(d.Config.Krew.Plugins) == 0) {
		_, err := os.Stat(filepath.Join(bin, "kubectl-krew"))
		if errors.Is(err, fs.ErrNotExist) {
			return []Check{{Name: "path-krew", Status: OK, Detail: "krew not used"}}
		}
	}
	return pathCheck(d, "path-krew", bin)
}

func configured(d Deps) []catalog.Tool {
	names := make([]string, 0, len(d.Config.CLIs))
	for n := range d.Config.CLIs {
		names = append(names, n)
	}
	sort.Strings(names)
	var out []catalog.Tool
	for _, n := range names {
		if t, ok := d.Catalog.Get(n); ok {
			out = append(out, t)
		}
	}
	return out
}

func shadowed(_ context.Context, d Deps) []Check {
	var found, problems []string
	if onPath(d, d.P.Bin) {
		for _, t := range configured(d) {
			for _, b := range t.Binaries {
				if _, err := os.Lstat(filepath.Join(d.P.Bin, b)); err != nil {
					if !errors.Is(err, fs.ErrNotExist) {
						problems = append(problems, err.Error())
					}
					continue
				}
				for _, dir := range pathDirs(d) {
					if dir == "" {
						continue
					}
					if filepath.Clean(dir) == filepath.Clean(d.P.Bin) {
						break
					}
					p := filepath.Join(dir, b)
					fi, err := os.Stat(p)
					if err != nil {
						if !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR) {
							problems = append(problems, err.Error())
						}
						continue
					}
					if fi.Mode().IsRegular() && fi.Mode().Perm()&0o111 != 0 && !d.Store.Owned(p) {
						found = append(found, p)
						break
					}
				}
			}
		}
	}
	if len(problems) > 0 {
		return []Check{{Name: "shadowed", Status: UNREACHABLE, Detail: strings.Join(problems, "; ")}}
	}
	if len(found) == 0 {
		return []Check{{Name: "shadowed", Status: OK, Detail: "no managed binary is shadowed"}}
	}
	return []Check{{
		Name: "shadowed", Status: WARN, Detail: "shadowed by " + strings.Join(found, ", "),
		Fix: "run kgear takeover",
	}}
}

func oldVersioned(_ context.Context, d Deps) []Check {
	var res []*regexp.Regexp
	for _, t := range configured(d) {
		for _, b := range t.Binaries {
			res = append(res, regexp.MustCompile(`^`+regexp.QuoteMeta(b)+`-\d+-\d+-\d+`))
		}
	}
	var found, problems []string
	seen := map[string]bool{}
	for _, dir := range pathDirs(d) {
		if dir == "" || seen[filepath.Clean(dir)] {
			continue
		}
		seen[filepath.Clean(dir)] = true
		ents, err := os.ReadDir(dir)
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR) {
				problems = append(problems, err.Error())
			}
			continue // a PATH entry that does not exist holds no files
		}
		for _, e := range ents {
			for _, re := range res {
				if p := filepath.Join(dir, e.Name()); re.MatchString(e.Name()) && !d.Store.Owned(p) {
					found = append(found, p)
					break
				}
			}
		}
	}
	if len(problems) > 0 {
		return []Check{{Name: "old-versioned", Status: UNREACHABLE, Detail: strings.Join(problems, "; ")}}
	}
	if len(found) == 0 {
		return []Check{{Name: "old-versioned", Status: OK, Detail: "no stray versioned binaries"}}
	}
	return []Check{{
		Name: "old-versioned", Status: WARN, Detail: "not managed by kgear: " + strings.Join(found, ", "),
		Fix: removeFix(d, found),
	}}
}

// removeFix is the command that deletes paths: plain rm for the user's own
// files, sudo rm only for the ones outside $HOME.
func removeFix(d Deps, paths []string) string {
	var mine, sys []string
	for _, p := range paths {
		if d.P.Home != "" && strings.HasPrefix(p, d.P.Home+string(filepath.Separator)) {
			mine = append(mine, shellQuote(p))
		} else {
			sys = append(sys, shellQuote(p))
		}
	}
	var cmds []string
	if len(mine) > 0 {
		cmds = append(cmds, "rm "+strings.Join(mine, " "))
	}
	if len(sys) > 0 {
		cmds = append(cmds, "sudo rm "+strings.Join(sys, " "))
	}
	return strings.Join(cmds, "; ")
}

var plainWord = regexp.MustCompile(`^[A-Za-z0-9_./@+:,=-]+$`)

// shellQuote single-quotes s when the shell would otherwise split or expand it.
func shellQuote(s string) string {
	if plainWord.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// completionTools are the catalog tools that print their own completion.
var completionTools = []string{"kubectl", "helm", "talosctl", "k9s", "flux", "kustomize", "argocd", "cilium", "velero", "kind", "stern"}

func completions(_ context.Context, d Deps) []Check {
	shells := checkedShells(d)
	if len(shells) == 0 {
		return nil
	}
	var tools []string
	for _, t := range completionTools {
		if _, ok := d.Config.CLIs[t]; ok {
			tools = append(tools, t)
		}
	}
	sort.Strings(tools)
	primary := shells[0]
	if len(tools) == 0 {
		return []Check{{Name: "completions", Status: OK, Detail: primary + ": no configured tool needs completions"}}
	}
	var setups []shellSetup
	for i, sh := range shells {
		su, err := readSetup(d, sh)
		switch {
		case err != nil && i == 0:
			return []Check{{Name: "completions", Status: UNREACHABLE, Detail: err.Error()}}
		case err != nil:
			continue // a second shell's files only add; the first was read
		}
		setups = append(setups, su)
	}
	var found, missing []string
	foundIn := map[string]bool{}
	for _, t := range tools {
		ok := false
		for _, su := range setups {
			if su.has(t) {
				ok, foundIn[su.shell] = true, true
				break
			}
		}
		if ok {
			found = append(found, t)
		} else {
			missing = append(missing, t)
		}
	}
	if len(missing) == 0 {
		var in []string
		for _, sh := range shells {
			if foundIn[sh] {
				in = append(in, sh)
			}
		}
		return []Check{{Name: "completions", Status: OK, Detail: strings.Join(in, " and ") + " completions found for " + strings.Join(found, ", ")}}
	}
	fixes := make([]string, len(missing))
	for i, t := range missing {
		fixes[i] = fmt.Sprintf("source <(%s completion %s)", t, primary)
	}
	return []Check{{
		Name: "completions", Status: WARN,
		Detail: "could not find completions for " + strings.Join(missing, ", ") + " in your " + primary + " setup",
		Fix:    "add to " + tildeHome(d, setups[0].rc) + ": " + strings.Join(fixes, "; "),
	}}
}

func cronCheck(_ context.Context, d Deps) []Check {
	line, err := d.Cron()
	switch {
	case err != nil && errors.Is(err, exec.ErrNotFound):
		return []Check{{Name: "cron", Status: WARN, Detail: "crontab not available"}}
	case err != nil:
		return []Check{{Name: "cron", Status: UNREACHABLE, Detail: err.Error()}}
	case line == "":
		return []Check{{Name: "cron", Status: WARN, Detail: "no kgear line in crontab", Fix: "run kgear cron install"}}
	}
	bin, ok := cronCommand(line)
	if !ok {
		return []Check{{Name: "cron", Status: FAIL, Detail: "malformed crontab line: " + line, Fix: "run kgear cron install"}}
	}
	if _, err := os.Stat(bin); err != nil {
		return []Check{{Name: "cron", Status: FAIL, Detail: "crontab runs " + bin + ", which does not exist", Fix: "run kgear cron install"}}
	}
	return []Check{{Name: "cron", Status: OK, Detail: "crontab runs " + bin}}
}

// cronCommand returns the first word of the command in a crontab line (the
// field after the five schedule fields), undoing the shell quoting and the
// \% escaping that cron.Line applies. ok is false for a malformed line.
func cronCommand(line string) (word string, ok bool) {
	rest := strings.TrimLeft(line, " \t")
	for range 5 {
		i := strings.IndexAny(rest, " \t")
		if i < 0 {
			return "", false
		}
		rest = strings.TrimLeft(rest[i:], " \t")
	}
	rest = strings.ReplaceAll(rest, `\%`, "%") // cron unescapes \% before the shell runs
	var b strings.Builder
	for i := 0; i < len(rest); i++ {
		c := rest[i]
		switch {
		case c == ' ' || c == '\t':
			return b.String(), b.Len() > 0
		case c == '\'':
			j := strings.IndexByte(rest[i+1:], '\'')
			if j < 0 {
				return "", false
			}
			b.WriteString(rest[i+1 : i+1+j])
			i += j + 1
		case c == '"':
			i++
			for ; i < len(rest) && rest[i] != '"'; i++ {
				if rest[i] == '\\' && i+1 < len(rest) && strings.IndexByte(`"\$`+"`", rest[i+1]) >= 0 {
					i++
				}
				b.WriteByte(rest[i])
			}
			if i >= len(rest) {
				return "", false
			}
		case c == '\\' && i+1 < len(rest):
			i++
			b.WriteByte(rest[i])
		default:
			b.WriteByte(c)
		}
	}
	return b.String(), b.Len() > 0
}

func lastSync(_ context.Context, d Deps) []Check {
	s, err := d.Summary()
	switch {
	case err != nil:
		return []Check{{Name: "last-sync", Status: UNREACHABLE, Detail: err.Error()}}
	case s == nil:
		return []Check{{Name: "last-sync", Status: WARN, Detail: "kgear sync has never run", Fix: "run kgear sync"}}
	case s.Failures > 0:
		return []Check{{
			Name: "last-sync", Status: WARN,
			Detail: fmt.Sprintf("last sync failed (%d): %s", s.Failures, strings.Join(s.Errors, "; ")),
			Fix:    "run kgear sync",
		}}
	}
	if age := d.Now().Sub(s.At); age > staleAfter {
		return []Check{{
			Name: "last-sync", Status: WARN,
			Detail: fmt.Sprintf("last sync was %d days ago", int(age.Hours()/24)), Fix: "run kgear sync",
		}}
	}
	return []Check{{Name: "last-sync", Status: OK, Detail: "last sync " + s.At.Format("2006-01-02 15:04")}}
}

func unmanaged(_ context.Context, d Deps) []Check {
	var found []string
	for _, t := range configured(d) {
		found = append(found, d.Store.Conflicts(t)...)
	}
	if len(found) == 0 {
		return []Check{{Name: "unmanaged", Status: OK, Detail: "no unmanaged files in the way"}}
	}
	return []Check{{
		Name: "unmanaged", Status: WARN, Detail: "not managed by kgear: " + strings.Join(found, ", "),
		Fix: "run kgear and move them aside so it can manage them",
	}}
}

var minorRe = regexp.MustCompile(`v?(\d+)\.(\d+)`)

func minorOf(v string) (major, minor int, ok bool) {
	m := minorRe.FindStringSubmatch(v)
	if m == nil {
		return 0, 0, false
	}
	major, _ = strconv.Atoi(m[1])
	minor, _ = strconv.Atoi(m[2])
	return major, minor, true
}

func absInt(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func kubeSkew(ctx context.Context, d Deps) []Check {
	if d.Kubectl == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, queryTimout)
	defer cancel()
	out, _, err := d.R.Run(ctx, nil, d.Kubectl, "version", "-o", "json", "--request-timeout=5s")
	if err != nil {
		if strings.Contains(err.Error(), "current-context") {
			return []Check{{Name: "kube-skew", Status: WARN, Detail: "no current context"}}
		}
		return []Check{{Name: "kube-skew", Status: UNREACHABLE, Detail: err.Error()}}
	}
	var v struct {
		Client struct {
			GitVersion string `json:"gitVersion"`
		} `json:"clientVersion"`
		Server *struct {
			GitVersion string `json:"gitVersion"`
		} `json:"serverVersion"`
	}
	if err := json.Unmarshal(out, &v); err != nil {
		return []Check{{Name: "kube-skew", Status: UNREACHABLE, Detail: "cannot parse kubectl version output: " + err.Error()}}
	}
	if v.Server == nil {
		return []Check{{Name: "kube-skew", Status: WARN, Detail: "no current context"}}
	}
	cM, cm, ok1 := minorOf(v.Client.GitVersion)
	sM, sm, ok2 := minorOf(v.Server.GitVersion)
	if !ok1 || !ok2 {
		return []Check{{Name: "kube-skew", Status: UNREACHABLE, Detail: fmt.Sprintf("cannot read versions %q and %q", v.Client.GitVersion, v.Server.GitVersion)}}
	}
	detail := fmt.Sprintf("client %s, server %s", v.Client.GitVersion, v.Server.GitVersion)
	if cM != sM || absInt(cm-sm) > 1 {
		return []Check{{
			Name: "kube-skew", Status: WARN, Detail: detail,
			Fix: fmt.Sprintf("pin kubectl to the server minor in the kgear config: kubectl: {track: \"%d.%d\"}", sM, sm),
		}}
	}
	return []Check{{Name: "kube-skew", Status: OK, Detail: detail}}
}

func talosSkew(ctx context.Context, d Deps) []Check {
	if d.Talosctl == "" {
		return nil
	}
	if _, ok := d.Config.CLIs["talosctl"]; !ok {
		return nil
	}
	cfgPath := d.Getenv("TALOSCONFIG")
	if cfgPath == "" {
		cfgPath = filepath.Join(d.P.Home, ".talos", "config")
	}
	if _, err := os.Stat(cfgPath); err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, queryTimout)
	defer cancel()
	out, _, err := d.R.Run(ctx, nil, d.Talosctl, "version")
	if err != nil {
		return []Check{{Name: "talos-skew", Status: UNREACHABLE, Detail: err.Error()}}
	}
	var client string
	var servers []string
	section := ""
	for _, l := range strings.Split(string(out), "\n") {
		t := strings.TrimSpace(l)
		switch {
		case t == "Client:":
			section = "client"
		case t == "Server:":
			section = "server"
		case strings.HasPrefix(t, "Tag:"):
			tag := strings.TrimSpace(strings.TrimPrefix(t, "Tag:"))
			if section == "client" && client == "" {
				client = tag
			} else if section == "server" {
				servers = append(servers, tag)
			}
		}
	}
	if client == "" || len(servers) == 0 {
		return []Check{{Name: "talos-skew", Status: UNREACHABLE, Detail: "talosctl version printed no client or server tag"}}
	}
	cM, cm, ok := minorOf(client)
	if !ok {
		return []Check{{Name: "talos-skew", Status: UNREACHABLE, Detail: "cannot read version " + client}}
	}
	detail := fmt.Sprintf("client %s, server %s", client, strings.Join(slices.Compact(slices.Clone(servers)), ", "))
	for _, s := range servers {
		sM, sm, ok := minorOf(s)
		if !ok {
			return []Check{{Name: "talos-skew", Status: UNREACHABLE, Detail: "cannot read version " + s}}
		}
		if sM != cM || sm != cm {
			return []Check{{
				Name: "talos-skew", Status: WARN, Detail: detail,
				Fix: fmt.Sprintf("pin talosctl to the server minor in the kgear config: talosctl: {track: \"%d.%d\"}", sM, sm),
			}}
		}
	}
	return []Check{{Name: "talos-skew", Status: OK, Detail: detail}}
}
