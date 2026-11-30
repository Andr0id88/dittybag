# TUI guide

[Back to README](../README.md) · [Command reference](reference.md)

A walkthrough of the screens, version picker, apply workflow and keyboard controls.

- [Tour](#tour)
- [Home](#home)
- [CLIs and the details pane](#clis-and-the-details-pane)
- [Version picker and policies](#version-picker-and-policies)
- [Applying changes](#applying-changes)
- [Krew setup](#krew-setup)
- [Adding Helm repositories and plugins](#adding-helm-repositories-and-plugins)
- [Finishing handover](#finishing-handover)
- [Health](#health)
- [Keys](#keys)
- [Themes](#themes)

## Tour

The screenshots below are the real screen as plain text, taken in a 120-column terminal.

| Tab | What it is for |
|---|---|
| **Home** | Where kgear opens: five cards and up to five next steps |
| **CLIs** | The tools in the [catalog](../README.md#supported-tools), each with its own version policy |
| **Krew plugins** | Any plugin from the krew index (krew itself is installed for you when needed) |
| **Helm repos** | Repo name and URL; `a` adds one |
| **Helm plugins** | Plugins by URL; `a` adds one |
| **Health** | The [`doctor`](reference.md#kgear-doctor) checks, the cron line and old copies to retire |

The header shows the version and a summary: how many items are in the config, what apply would do (`4 to install`, `nothing to apply`, `checking…` while versions are looked up), the last sync and whether cron runs it. Each tab carries a count: what is in the config, or on Health the checks that need a look. The screen fits 80x24; below 110 columns the details pane is hidden and `i` opens it over the list, and on terminals wider than 150 columns the screen stays 150 wide and centred.

### Home

```
 kgear v0.1.0                                               7 in config · nothing to apply · last sync 2m ago · cron on
╭ Home ── CLIs 7 ── Krew plugins 0 ── Helm repos 0 ── Helm plugins 0 ── Health 3 ──────────────────────────────────────╮
│                                                                                                                      │
│ ╭────────────────────────────────────╮ ╭────────────────────────────────────╮ ╭────────────────────────────────────╮ │
│ │ Tools                              │ │ Updates                            │ │ Health                             │ │
│ │ 7                                  │ │ ↑ 1                                │ │ ! 3                                │ │
│ │ 7 CLIs                             │ │ U, then s                          │ │ need attention                     │ │
│ ╰────────────────────────────────────╯ ╰────────────────────────────────────╯ ╰────────────────────────────────────╯ │
│ ╭────────────────────────────────────╮ ╭────────────────────────────────────╮                                        │
│ │ Cron                               │ │ Last sync                          │                                        │
│ │ ✓ on                               │ │ 2m ago                             │                                        │
│ │ weekdays at 11:10                  │ │ nothing changed                    │                                        │
│ ╰────────────────────────────────────╯ ╰────────────────────────────────────╯                                        │
│                                                                                                                      │
│  NEXT STEPS 3 ────────────────────────────────────────────────────────────────────────────────────────────────────── │
│ ▌ ↑ 1 update available on the CLIs tab                                                                       enter   │
│   ! 1 old copy shadows a managed tool; see how to fix it                                                     enter   │
│   ! 3 health checks need attention                                                                           enter   │
│                                                                                                                      │
╰──────────────────────────────────────────────────────────────────────────────────────────────────────────────────────╯

  enter  show updates   j/k  move   r  recheck   tab  next tab   q  quit   ?  help
```

Five cards: tools managed, updates available, health, cron and the last sync. Status values carry a glyph (`✓`, `↑`, `!`, `○`), so nothing depends on colour alone. Below them, up to five next steps: changes ready to apply, items that can't be applied, updates on the CLIs tab, old copies that shadow a managed tool, health checks that need a look, cron being off, and, while nothing is saved yet, a reminder that `s` applies and `w` keeps the selection. `enter` on a step goes where it says (the review screen, the CLIs tab, the Health tab or the takeover commands); it never applies anything by itself.

On the very first run kgear starts with a welcome card instead: what it found on the machine and what happens next. Any key continues to the CLIs tab, where a reminder stays until the first apply or save. The welcome is shown once (`ui.yaml` remembers it); until you save, each start looks for installed tools again, and quitting says that nothing was saved.

### CLIs and the details pane

```
 kgear v0.1.0                                               7 in config · nothing to apply · last sync 2m ago · cron on
╭ Home ── CLIs 7 ── Krew plugins 0 ── Helm repos 0 ── Helm plugins 0 ── Health 2 ─┬────────────────────────────────────╮
│      TOOL          POLICY         INSTALLED        STATUS                       │ kubectl                            │
│  MANAGED 7 ──────────────────────────────────────────────────────────────────── │ Kubernetes command-line client     │
│  ✓ ● helm          latest         4.3.2            up to date                   │                                    │
│  ✓ ● k9s           latest         0.51.0           up to date                   │ policy    pinned to 1.36.6         │
│ ▌↑ ● kubectl       pinned 1.36.6  1.36.6           pinned · 1.37.3 available    │ status                             │
│  ✓ ● kubectx       latest         0.11.0           up to date                   │   pinned · 1.37.3 available        │
│  ✓ ● stern         latest         1.35.0           up to date                   │ versions  ● 1.36.6  active         │
│  ✓ ● talosctl      1.13.x         1.13.13, 1.14.7  up to date                   │ available 1.37.3  1.37.2  1.37.1   │
│  ✓ ● yq            latest         4.54.3           up to date                   │           1.37.0  1.36.7           │
│                                                                                 │ on apply  no change                │
│  AVAILABLE 11 ───────────────────────────────────────────────────────────────── │ path      ~/.local/bin/kubectl     │
│  · ○ argocd        Argo CD command-line client                                  │ homepage                           │
│  · ○ cilium        Cilium command-line client                                   │   https://kubernetes.io/docs/      │
│  · ○ cmctl         cert-manager command-line client                             │   reference/kubectl/               │
│  · ○ flux          GitOps toolkit CLI                                           │                                    │
│  · ○ kind          Kubernetes in Docker                                         │ keys       space  untick           │
│  · ○ kubeconform   Kubernetes manifest validator                                │            enter  pick a version   │
│  · ○ kubens        Switch between Kubernetes namespaces                         │            p      change policy    │
│  · ○ kubeseal      Sealed Secrets client                                        │            u      update in major  │
│  · ○ kustomize     Customize Kubernetes manifests                               │                                    │
╰─────────────────────────────────────────────────────────────────────────────────┴────────────────────── 1-16 of 18 ──╯
 Kubernetes command-line client
  space  untick   enter  versions   p  policy   u  update   /  filter   r  recheck   tab  next tab   q  quit   ?  help
```

- **Groups.** MANAGED (in the config or installed by kgear), ON THIS SYSTEM (a copy on your PATH that kgear does not manage) and AVAILABLE (the rest of the catalog). Krew plugins are split into INSTALLED and AVAILABLE. Ticking or unticking never moves a row away from the cursor.
- **Columns.** A status glyph, then `●` ticked or `○` not, the name (a `*` marks a change you have not applied yet), the policy, the installed versions and the status.
- **Details pane** on the right: what the row is, its policy and status, the installed and available versions, what apply would do to it, its path and homepage, any copy elsewhere on your PATH, and the keys that work on it.
- **Message line** under the panel: the row's description, or the answer to the last key.

What the STATUS column of a CLI says:

| Glyph | Status | Meaning |
|---|---|---|
| `✓` | `up to date` | The active version is what the policy wants |
| `↑` | `1.11.5 available` | The policy allows a newer version; `s` installs it |
| `↑` | `major 4.3.2 available` | Up to date within its major; a new major is only taken when you pick it in the picker |
| `✓` | `pinned` | Pinned, and nothing newer exists in its major |
| `↑` | `pinned · 1.37.3 available` | Pinned, and its major has a newer release; `u` moves the pin there |
| `+` | `will install 0.51.0 to ~/.local/bin` | Ticked, not installed yet |
| `+` | `→ 1.10.7 on apply` | Apply switches to another version (a lower pin, say) |
| `+` | `inactive, 1.11.6 on apply` | Installed, but no version is active; apply activates one |
| `·` | `on PATH, not managed` | Unticked; a copy outside kgear is on your PATH |
| `!` | `not managed: /home/you/.local/bin/kubectl` | A file kgear does not own is in the way; apply asks before moving it aside |
| `·` | `installed, not in config` | kgear has versions of it, but it is not ticked; nothing removes it unless you untick it this session |
| `-` | `removed on apply` | You unticked it; apply removes every managed version |
| `…` | `checking...` | Its releases are being looked up |
| `·` | `versions not checked, press r` | The release lookup did not run or failed |

#### Version picker and policies

`enter` on a CLI lists its releases; `enter` again pins the one under the cursor (`ctrl+p` shows prereleases). Each release says its channel (`stable`, or `alpha`, `beta`, `rc`, `pre` for prereleases) and how long ago it was published; `latest` marks the newest stable release and `newest 1.36` the newest of each other minor line. `p` cycles between the three policies:

```yaml
clis:
  kubectl:  { pin: "1.34.2" }   # exact; never moves
  talosctl: { track: "1.11" }   # patch releases within 1.11 only
  k9s:      { track: latest }   # newest stable, but never across a major
```

- Prereleases are never picked automatically.
- `track: latest` never jumps a major version (helm 3 to 4 changes the plugin model). A new major shows up as `major 4.3.2 available` and only happens when you pick it in the picker.
- `u` moves a pin or a minor line as far as its major allows and says what changed (`kubectl: 1.34.1 -> 1.37.3`); `U` does it for every ticked CLI, and `ctrl+z` takes it back.
- A CLI adopted on the first run gets `track: "<its major.minor>"`, never `latest`, so the first sync cannot surprise you.

Every installed version stays callable. Besides the active link, the bin dir gets one link per installed version:

```console
$ ls ~/.local/bin | grep talosctl
talosctl
talosctl-1-13-13
talosctl-1-14-7
$ talosctl-1-14-7 version --client --short
```

Versions live in `~/.local/share/kgear/tools/<tool>/<version>/`; the bin dir only holds symlinks. kgear never overwrites a file in the bin dir that it does not own: it shows up as `not managed`, and the TUI asks before moving it aside to `<file>.pre-kgear`.

### Applying changes

`s` opens the review: what gets installed, switched, moved aside and removed, grouped, with removals in red. `y` saves the selection to the config and applies it; `n` goes back.

```
   Applying 12 changes

   ✓ helm 4.3.2       activated
   ⠇ kubectl 1.36.6   ███████████░░░░░░░░░░░░░░░░░░░░░░░░░░░░░  28%  16.8/59.6 MB
   ⠇ k9s 0.51.0       █████████████████████████████░░░░░░░░░░░  73%  30.4/41.4 MB
   ⠇ kubectx 0.11.0   downloaded
   ⠇ stern 1.35.0     ███████████████░░░░░░░░░░░░░░░░░░░░░░░░░  38%  5.6/14.7 MB
   · talosctl 1.14.7  install

   2 of 12 done · 3 downloading · 14.8 MB/s · ctrl+c cancels
```

- **Three downloads at a time,** each with a live progress bar, then `downloaded` once it is verified. Installs and switches still happen one by one, in plan order. One failed download does not stop the others.
- **`ctrl+c` cancels.** Downloads stop, nothing further runs, and a version is only moved into place once it is complete, so a cancel never leaves half a version behind. `ctrl+c` again quits at once.
- **The result** says how long it took and what happened (`Done in 19s: 12 changes, 0 failed`), lists failures with the reason, and after a cancel what did not run. Your selection is saved either way, so the next apply or sync picks up what is left. When old copies still shadow a tool you just installed, `t` shows how to retire them.

Unticking something that is installed removes it on apply, after a review that lists exactly what goes. `w` saves the selection without installing anything; the next `s` or sync installs it.

### Krew setup

On a machine without krew, open **Krew plugins** and press `enter` to select setup. This also selects kubectl if needed. Press `s` to review the installation, then `y` to apply it. Nothing is installed merely by visiting the tab. After setup, the plugin list reloads automatically.

Setup is saved as `krew.enabled: true`, so you can save it with `w` or carry it to another machine through export/import. Selecting a plugin also installs krew when needed, even without this setting.

### Adding Helm repositories and plugins

On **Helm repos**, press `a` (**add repository**), enter a short name, press `enter`, enter the chart repository URL, then press `enter` again. For example, use `example` and `https://charts.example.com`. On **Helm plugins**, `a` opens a plugin URL field instead. `esc` cancels the form.

Adding an entry selects Helm if it is not already configured. Press `s` to review the dependency and the new entry together, then `y` to apply them. You can undo the selection with `ctrl+z` before applying.

### Finishing handover

After an apply, if old copies still take precedence on PATH, `enter` opens **Finish handover to kgear**. The managed replacements are already installed. The screen explains which copies need attention and shows the commands to retire them or adjust PATH.

1. Review the commands and package warnings.
2. Press `c` (**copy commands**), then paste and run them in your shell. Only live commands go to the clipboard; explanatory comments and unknown-owner suggestions stay out.
3. Press `r` (**recheck**) to inspect the machine again. The screen reports completion when no copies, PATH steps or unreadable directories remain.

`esc` returns without removing anything. The Home and Health tabs keep the remaining work accessible. If you changed your shell startup file, open a new shell and restart kgear before rechecking: a running process cannot inherit the new PATH.

### Health

```
 kgear v0.1.0                                               7 in config · nothing to apply · last sync 1m ago · cron on
╭ Home ── CLIs 7 ── Krew plugins 0 ── Helm repos 0 ── Helm plugins 0 ── Health 3 ─┬────────────────────────────────────╮
│      CHECK           STATUS              DETAIL                                 │ shadowed                           │
│  ✓   cron            on (10 11 * * 1-5)  crontab runs /home/you/.local/bin/kge… │                                    │
│                                                                                 │ status    WARN                     │
│  NEEDS ATTENTION 3 ──────────────────────────────────────────────────────────── │ detail                             │
│ ▌!   shadowed        WARN                shadowed by /home/you/bin/kubectl      │   shadowed by                      │
│  !   completions     WARN                could not find completions for helm, … │   /home/you/bin/kubectl            │
│  ?   kube-skew       UNREACHABLE         kubectl: exit status 1: The connectio… │ fix       run kgear takeover       │
│                                                                                 │                                    │
│  PASSING 6 ──────────────────────────────────────────────────────────────────── │ enter shows how to remove the old  │
│  ✓   config          OK                  config loaded                          │ copies                             │
│  ✓   path-bin        OK                  /home/you/.local/bin is on PATH        │ c copies the fix                   │
│  ✓   path-krew       OK                  krew not used                          │                                    │
│  ✓   old-versioned   OK                  no stray versioned binaries            │                                    │
│  ✓   last-sync       OK                  last sync 2026-11-30 19:27             │                                    │
│  ✓   unmanaged       OK                  no unmanaged files in the way          │                                    │
│                                                                                 │                                    │
│                                                                                 │                                    │
│                                                                                 │                                    │
╰─────────────────────────────────────────────────────────────────────────────────┴────────────────────────────────────╯
 fix: run kgear takeover
  enter  show commands   c  copy fix   /  filter   r  run checks   tab  next tab   q  quit   ?  help
```

The same checks as [`kgear doctor`](reference.md#kgear-doctor), worst first, with the details and fix of the row under the cursor in the pane. The checks that only read this machine run when the TUI starts; `r` runs them again. The cluster checks (`kube-skew`, `talos-skew`) never run on their own: only after the Health tab has been open for half a second, or when you press `r` on it. Until then they are listed as NOT CHECKED.

- **cron** is the first row. `enter` opens a confirm screen with the exact crontab line it adds or removes; only `y` changes the crontab, and every other line stays as it is.
- **shadowed** and **old-versioned**: `enter` opens the commands that retire the old copies (the same as [`kgear takeover`](reference.md#moving-off-system-copies)). `c` copies only the runnable commands; paste them in a shell. kgear never runs them itself.
- **`c`** on any other check copies its fix, or its detail when there is no fix.

## Keys

The same list is on `?` inside the TUI, and the key bar at the bottom shows the keys that work on the current screen.

| Key | What it does |
|---|---|
| **Move** | |
| `j` `k` `↑` `↓` | Move the cursor |
| `g` `G` (`home` `end`) | First, last row |
| `pgup` `pgdn` (`ctrl+u` `ctrl+d`) | Page up, down |
| `tab` `shift+tab`, `h` `l`, `←` `→`, `1`-`6` | Switch tab (`1` is Home) |
| mouse | Click a tab to switch, a row to select it, a row's `●`/`○` to tick it; the wheel scrolls |
| **Select** | |
| `space` (`x`) | Tick or untick |
| `A` `N` | Tick, untick every row shown (after the filter); `A` asks first above 20 rows |
| `enter` (`v`) | CLIs: open the version picker to pin an exact version (`ctrl+p` there shows prereleases) |
| `enter` | Home: do the selected next step |
| `enter` | Health: turn the cron line on or off, or show the commands for old copies |
| `p` | Cycle the policy: latest, then pinned to the active version, then its minor line |
| `u` `U` | Update within the major: a pin moves to the newest release of its major, a minor line to the newest minor (`U`: every ticked CLI) |
| `a` | Add a helm repo or plugin (on those tabs) |
| **View** | |
| `/` | Filter by name or description; `esc` clears |
| `i` | Details of the row, when the pane is hidden |
| `o` | Open the row's web page; without a browser the URL is shown and copied |
| `c` | Copy the binary's path, the repo or plugin URL, or a check's fix |
| `r` | Check again (versions and the local checks; on Health every check) and reload the config when it changed on disk |
| `T` | Next [theme](#themes) |
| **Apply** | |
| `s` | Review and apply |
| `w` | Save the selection, install nothing |
| **Other** | |
| `ctrl+z` `ctrl+y` | Undo, redo |
| `q` | Quit; asks first when there are unsaved changes |
| `?` | Help |
| `ctrl+c` | Quit; while applying, cancel |

`c` copies through the terminal (OSC 52), which also works over SSH in terminals that support it.

The mouse is on by default. It takes over the terminal's own text selection, so `kgear --no-mouse` (or `KGEAR_NO_MOUSE=1`) leaves the mouse to the terminal.

## Themes

| Theme | Looks like |
|---|---|
| `kgear` | The default: kgear's own palette, tuned for dark and light backgrounds |
| `terminal` | Only your terminal's 16 ANSI colours, so it follows your colour scheme |
| `mono` | No colour at all: bold, faint, reverse and underline |

`T` in the TUI switches to the next theme at once and remembers it in `~/.config/kgear/ui.yaml` (not in `config.yaml`, which `sync` reads). To choose at start: `kgear --theme terminal`, or `KGEAR_THEME=terminal`. The flag wins over the variable, and both win over the saved choice. `NO_COLOR` (any value) always means `mono`. Every status carries a glyph or a word, so no theme relies on colour alone.
