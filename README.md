<img align="right" width="180" src="docs/kgear.svg" alt="The kgear illustration: a canvas bag with a ship's wheel, a wrench and a screwdriver peeking out">

# kgear

Your Kubernetes gear: install, pin, switch and keep current, from one TUI.

[![Release](https://img.shields.io/github/v/release/Andr0id88/kgear?include_prereleases&sort=semver)](https://github.com/Andr0id88/kgear/releases)
[![CI](https://img.shields.io/github/actions/workflow/status/Andr0id88/kgear/ci.yml?branch=main&label=CI)](https://github.com/Andr0id88/kgear/actions/workflows/ci.yml)
[![Go Report Card](https://goreportcard.com/badge/github.com/Andr0id88/kgear)](https://goreportcard.com/report/github.com/Andr0id88/kgear)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)
[![Platforms](https://img.shields.io/badge/platforms-linux%20%7C%20macOS-lightgrey)](#install)

<br clear="right">

![kgear demo: the first-run welcome, ticking tools in a filtered list, pinning an older kubectl in the version picker, applying with parallel downloads, then the Home tab and the themes](docs/demo.gif)

```sh
curl -fsSL https://raw.githubusercontent.com/Andr0id88/kgear/main/install.sh | sh
```

Pin a version with `KGEAR_VERSION`: `curl -fsSL https://raw.githubusercontent.com/Andr0id88/kgear/main/install.sh | KGEAR_VERSION=vX.Y.Z sh`

## Why kgear

- **One place for every Kubernetes CLI and plugin.** kubectl, helm, talosctl, k9s and 14 more, krew plugins, helm repos and helm plugins: one screen and one config file instead of a pile of install scripts.
- **The right version for each cluster, side by side.** Pin a CLI, follow a minor line or track the latest release. Every installed version stays callable by name (`kubectl-1-34-2`), so an old cluster and a new one are one command apart.
- **Safe by design.** Every download is checked against the upstream sha256, nothing ever runs `sudo`, and kgear never changes your cluster: the only commands it runs against one are `kubectl version` and `talosctl version`.

## Quick start (60 seconds)

```sh
curl -fsSL https://raw.githubusercontent.com/Andr0id88/kgear/main/install.sh | sh
kgear
```

1. kgear looks at what is already on the machine and ticks it (on an empty machine: kubectl, helm, k9s and kubectx). A welcome card says what it found; any key continues.
2. Tick what you want with `space`, and press `enter` on a CLI to pin an exact version.
3. Press `s` to review the plan, then `y` to apply it. Nothing changes before that.

Then keep it current on weekdays without thinking about it:

```sh
kgear cron install
```

## Contents

- [Install](#install)
- [Tour](#tour): [Home](#home), [CLIs](#clis-and-the-details-pane), [applying](#applying-changes), [Health](#health)
- [Keys](#keys) and [themes](#themes)
- [Quick commands](#quick-commands)
- [Keeping tools current](#keeping-tools-current)
- [Doctor, cleanup, takeover, self-update](#kgear-doctor)
- [Supported tools](#supported-tools), [config](#config-file), [comparison](#how-is-this-different-from-arkade-mise-or-aqua), [safety](#safety-model)

## Install

**One-liner** (Linux and macOS, amd64 and arm64):

```sh
curl -fsSL https://raw.githubusercontent.com/Andr0id88/kgear/main/install.sh | sh
```

It downloads the latest release into a temporary directory under `$HOME`, verifies it against the release's `checksums.txt` and installs `kgear` to `~/.local/bin`. Before the first stable release, the installer picks the newest prerelease. It never uses `sudo` and never edits your shell startup files; if the bin dir is not on your PATH it prints the line to add.

| Variable | Default | Meaning |
|---|---|---|
| `KGEAR_VERSION` | latest release | Install a specific tag, e.g. `vX.Y.Z` |
| `KGEAR_BIN_DIR` | `~/.local/bin` | Where to put the binary |

```sh
curl -fsSL https://raw.githubusercontent.com/Andr0id88/kgear/main/install.sh | KGEAR_BIN_DIR="$HOME/bin" sh
```

**With Go** (1.27.4 or newer):

```sh
go install github.com/Andr0id88/kgear@latest
```

**Manual download:** grab `kgear_<version>_<os>_<arch>.tar.gz` from the [releases page](https://github.com/Andr0id88/kgear/releases), check it against `checksums.txt`, unpack it and put `kgear` somewhere on your PATH.

<details>
<summary>macOS notes</summary>

- `~/.local/bin` is not on the PATH by default. Add it to `~/.zshrc`:

  ```sh
  export PATH="$HOME/.local/bin:$PATH"
  ```

  `kgear doctor` tells you when it is missing.
- Binaries fetched with `curl` (the one-liner, and every tool kgear installs) are not quarantined. If you downloaded the tarball with a browser, clear the quarantine flag once:

  ```sh
  xattr -d com.apple.quarantine ./kgear
  ```

</details>

### Shell completion

`kgear completion <shell>` prints a completion script. It completes tool names, and for `kgear use` the version: installed versions, the minor lines from the last release lookup and `latest`. Completion reads only local files and never waits for the network.

```sh
# zsh, in ~/.zshrc (after compinit)
source <(kgear completion zsh)

# bash, in ~/.bashrc (needs the bash-completion package)
source <(kgear completion bash)

# fish
kgear completion fish > ~/.config/fish/completions/kgear.fish
```

## Tour

The screenshots below are the real screen as plain text, taken in a 120-column terminal.

| Tab | What it is for |
|---|---|
| **Home** | Where kgear opens: five cards and up to five next steps |
| **CLIs** | The tools in the [catalog](#supported-tools), each with its own version policy |
| **Krew plugins** | Any plugin from the krew index (krew itself is installed for you when needed) |
| **Helm repos** | Repo name and URL; `a` adds one |
| **Helm plugins** | Plugins by URL; `a` adds one |
| **Health** | The [`doctor`](#kgear-doctor) checks, the cron line and old copies to retire |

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

The same checks as [`kgear doctor`](#kgear-doctor), worst first, with the details and fix of the row under the cursor in the pane. The checks that only read this machine run when the TUI starts; `r` runs them again. The cluster checks (`kube-skew`, `talos-skew`) never run on their own: only after the Health tab has been open for half a second, or when you press `r` on it. Until then they are listed as NOT CHECKED.

- **cron** is the first row. `enter` opens a confirm screen with the exact crontab line it adds or removes; only `y` changes the crontab, and every other line stays as it is.
- **shadowed** and **old-versioned**: `enter` opens the commands that retire the old copies (the same as [`kgear takeover`](#moving-off-system-copies)). `c` copies them; paste them in a shell. kgear never runs them itself.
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

## Quick commands

When you know what you want, five commands do it without the TUI, for example when hopping between clusters that need different `talosctl` versions. They act only on the tools you name, never on other pending changes, krew or helm, and never contact a cluster.

```console
$ kgear use talosctl 1.13
switched talosctl 1.14.7 -> 1.13.13
$ kgear install yq
installed yq 4.54.3
$ kgear list
TOOL      POLICY      ACTIVE   INSTALLED        LATEST
helm      latest      4.3.2    4.3.2            4.3.2
k9s       latest      0.51.0   0.51.0           0.51.0
kubectl   pin 1.36.6  1.36.6   1.36.6           (1.37.3)
kubectx   latest      0.11.0   0.11.0           0.11.0
stern     latest      1.35.0   1.35.0           1.35.0
talosctl  1.13.x      1.13.13  1.14.7, 1.13.13  1.13.13
yq        latest      4.54.3   4.54.3           4.54.3
```

| Command | What it does |
|---|---|
| `kgear use <tool> <version>` | Sets the policy and applies it: `1.11.3` pins, `1.11` follows patch releases of 1.11, `latest` tracks the newest release within the current major. A tool that is not in the config is added. The version must exist as a release. |
| `kgear install <tool>[@<version>]...` | Adds tools and installs them. A new tool tracks `latest`; a configured tool keeps its policy unless you give a version. Without a config it creates one holding only these tools. |
| `kgear remove <tool>...` | Lists the config entry, versions and links that will go, then asks. `--yes` skips the question; without a terminal `--yes` is required. Files kgear does not own are left alone. |
| `kgear list` | A table of `TOOL POLICY ACTIVE INSTALLED LATEST`. LATEST is the newest release the policy allows; for a pinned tool, the newest stable release of its major in parentheses when that is newer than the pin. `--all` adds every catalog tool and marks copies outside kgear `(system)`. `--offline` skips the release lookup and the LATEST column. |
| `kgear outdated` | One line per tool whose policy now points at another version than the active one (`kubectl 1.34.1 -> 1.34.2`), or that is not installed yet, plus a note when a newer major exists (`(major 4.3.2 available)`). Pinned tools are not listed. |
| `kgear completion <shell>` | Prints a [completion script](#shell-completion) for bash, zsh, fish or PowerShell. |

`use`, `install` and `remove` take the same lock as `sync` and the TUI's apply, and read the config again once they hold it, so a change saved in the meantime (by the TUI, another command or an editor) is kept. A file in the bin dir that kgear does not own stops `use` and `install`: open `kgear` to take it over, or pass `--take-over` to move it aside to `<file>.pre-kgear`. The config is saved right before the change runs, so when a download fails or you press `ctrl+c` the new policy stays and the next run or sync finishes the job. These commands do not count as a sync.

Exit codes: `0` ok, `1` a lookup or change failed, `2` a bad tool or version, or the config missing or invalid, `3` another kgear is running.

## Keeping tools current

`kgear sync` applies the config without asking: it installs what is missing, updates CLIs that track a minor line or latest, upgrades krew and its plugins, runs `helm repo update` and updates helm plugins. It **never** moves a pinned CLI and **never** removes anything.

It is built for cron: no prompts, no colour, one line per change on stdout, errors on stderr. Downloads run three at a time, but the lines come out in plan order.

```console
$ kgear sync
upgraded talosctl 1.11.3 -> 1.11.5
upgraded krew plugin stern 1.31.0 -> 1.32.0
helm 4.3.2 available (major update, pick it in the TUI)
```

`kgear cron install` adds a weekday crontab entry (11:10, Monday to Friday) for the binary you run it with; `enter` on the Health tab's cron row does the same.

```console
$ kgear cron install
add:     10 11 * * 1-5 /home/you/.local/bin/kgear sync # kgear
Update your crontab? [y/N] y
crontab updated
```

`kgear cron remove` takes it out again. Both touch only the line marked `# kgear`; `--yes` skips the question.

| Exit code | Meaning |
|---|---|
| `0` | Everything is in place |
| `1` | One or more items failed (network, checksum, GitHub rate limit, ...) |
| `2` | Config file missing or invalid |
| `3` | Another kgear is changing things right now (sync, an apply in the TUI and the quick commands share one lock) |

GitHub release lists are cached with ETags. If you hit the anonymous rate limit (60 requests an hour), set `GITHUB_TOKEN` (or `GH_TOKEN`), or log in with `gh`: kgear picks up `gh auth token` on its own.

### Minimum release age

A release published today can be broken, or even malicious if an upstream project is compromised. To keep cron from installing one straight away while staying close to the newest version, give `sync` a minimum release age in the config:

```yaml
version: 1
minAge: 3d        # whole days (3d) or hours (36h); 0, empty or absent is off, at most 365d
clis:
  kubectl: { track: latest }
```

With `minAge` set, `kgear sync` only takes CLI releases that were published at least that long ago, and moves to the newest one that is. A release it holds back is printed once, for example `kubectl 1.36.7 held back by minAge: 2 more days`; the exit code stays 0. A tool that is not installed yet and has only younger releases is installed once one is old enough. A release whose publish date is unknown counts as old enough (every catalog tool comes from GitHub releases, which have dates). The active version is never moved back.

It affects only `kgear sync`. Installing from the TUI (`s`), `u` and `U`, the version picker, `kgear use`, `kgear install` and `kgear self-update` take what you choose at once. Pinned CLIs never move anyway. Krew plugins and helm repos and plugins are not affected: krew and helm update them themselves and kgear has no release dates for them. The TUI shows the wait (`1.36.7 available · sync waits 2 days`, and a `minAge` line in the details pane), and `kgear outdated` adds `(sync waits 2d)`.

It protects against a newly published bad or malicious release, not against the files of an older release being replaced: the checksums come from the same release.

## `kgear doctor`

A read-only health check. Every line is OK, WARN, FAIL or UNREACHABLE, with a one-line fix where there is one. A read that fails (an unreachable cluster, a `crontab -l` error) is reported as UNREACHABLE, never as OK.

```console
$ kgear doctor
OK           config         config loaded
OK           path-bin       /home/you/.local/bin is on PATH
OK           path-krew      krew not used
WARN         shadowed       shadowed by /home/you/bin/kubectl
  fix: run kgear takeover
OK           old-versioned  no stray versioned binaries
WARN         completions    could not find completions for helm, k9s, kubectl, stern, talosctl in your bash setup
  fix: add to ~/.bashrc: source <(helm completion bash); source <(k9s completion bash); source <(kubectl completion bash); source <(stern completion bash); source <(talosctl completion bash)
OK           cron           crontab runs /home/you/.local/bin/kgear
OK           last-sync      last sync 2026-11-30 19:27
OK           unmanaged      no unmanaged files in the way
UNREACHABLE  kube-skew      kubectl: exit status 1: The connection to the server localhost:8080 was refused - did you specify the right host or port?
```

The checks: the bin dir and `~/.krew/bin` on PATH, managed binaries shadowed by others earlier on PATH, leftover versioned binaries kgear does not manage, shell completions (bash and zsh: the startup files and the files they source, `fpath` directories, oh-my-zsh, antigen, zinit and zplug plugins, and bash-completion directories; the login shell is checked even where `$SHELL` names another), the cron line and whether its binary still exists, the last sync result and age, unmanaged files in the way, and version skew against the current kube context and Talos cluster. The only commands it runs against a cluster are `kubectl version` and `talosctl version`. Exit code 1 when a check fails; warnings and unreachable checks exit 0.

## Moving off system copies

A kubectl in `/usr/local/bin` or a distro package of k9s keeps shadowing the copy kgear manages. `kgear takeover` prints the commands that retire them, grouped so one copy-paste works. It only prints: kgear never runs `sudo` or removes a file it does not own.

```console
$ kgear takeover
# kgear manages these now; remove the old copies so they stop shadowing it.

# 1. Manual installs
sudo rm /usr/local/bin/kubectl

# 2. Package-managed copies
# k9s: /usr/bin/k9s
# yq: /usr/bin/yq
sudo dnf remove k9s yq

# Afterwards, `kgear doctor` should show no shadowed binaries.
```

- Only tools whose managed link works are listed, so nothing is suggested for removal before its replacement is in place.
- Owners are found with `rpm -qf`, `dpkg -S` or the Homebrew prefix (`brew uninstall`, no sudo; `rpm-ostree uninstall` on rpm-ostree systems). A package line warns when the package holds more than the tool.
- Files no package owns get `rm`, with `sudo` only when you cannot write to their directory. When the owner cannot be determined (snap and Nix paths among them), the commands are printed commented out with the reason.
- Copies later on PATH than kgear's bin dir no longer shadow anything and are listed as optional. When the bin dir would still lose on PATH, a last step adds the PATH line for your shell.
- In the TUI the same commands are one key away (`enter` on Health's shadowed or old-versioned row, or `t` after an apply), and quitting the TUI prints a one-line reminder while old copies remain.

Exit codes: `0` printed or nothing to do, `1` a directory on PATH could not be read (the rest is still printed), `2` config missing or invalid.

## `kgear cleanup`

Removes installed CLI versions you no longer use. It keeps the active version, the pinned version and the newest version older than the active one (for a quick rollback).

```console
$ kgear cleanup --dry-run
talosctl 1.14.7
dry run: 1 version would be removed
```

Without `--dry-run` it lists the same versions and asks before removing them; `--yes` skips the question.

## `kgear self-update`

Downloads the latest release for your OS and architecture, verifies it against `checksums.txt` and replaces the running binary in place; it does nothing when you are already up to date. A prerelease build also takes newer prereleases; a stable build only moves to stable releases. `kgear version` prints the version, commit and build date.

## Supported tools

Every CLI is downloaded from its upstream release and verified against the sha256 the project publishes. Tools without upstream checksums are left out on purpose: virtctl, for example, is available as the krew `virt` plugin instead.

<!-- tools:start -->

| Tool | What it is | Binaries |
|---|---|---|
| [argocd](https://argo-cd.readthedocs.io) | Argo CD command-line client | `argocd` |
| [cilium](https://cilium.io) | Cilium command-line client | `cilium` |
| [cmctl](https://cert-manager.io) | cert-manager command-line client | `cmctl` |
| [flux](https://fluxcd.io) | GitOps toolkit CLI | `flux` |
| [helm](https://helm.sh) | Kubernetes package manager | `helm` |
| [k9s](https://k9scli.io) | Terminal UI for Kubernetes clusters | `k9s` |
| [kind](https://kind.sigs.k8s.io) | Kubernetes in Docker | `kind` |
| [kubeconform](https://github.com/yannh/kubeconform) | Kubernetes manifest validator | `kubeconform` |
| [kubectl](https://kubernetes.io/docs/reference/kubectl/) | Kubernetes command-line client | `kubectl` |
| [kubectx](https://github.com/ahmetb/kubectx) | Switch between Kubernetes contexts | `kubectx` |
| [kubens](https://github.com/ahmetb/kubectx) | Switch between Kubernetes namespaces | `kubens` |
| [kubeseal](https://github.com/bitnami-labs/sealed-secrets) | Sealed Secrets client | `kubeseal` |
| [kustomize](https://kustomize.io) | Customize Kubernetes manifests | `kustomize` |
| [kyverno](https://kyverno.io) | Kyverno policy command-line client | `kyverno` |
| [stern](https://github.com/stern/stern) | Multi-pod log tailing for Kubernetes | `stern` |
| [talosctl](https://www.talos.dev) | Talos Linux command-line client | `talosctl` |
| [velero](https://velero.io) | Backup and restore Kubernetes resources | `velero` |
| [yq](https://github.com/mikefarah/yq) | YAML, JSON and XML processor | `yq` |

<!-- tools:end -->

Krew plugins come from the krew index and helm plugins from their own repositories; krew and helm verify those themselves.

## Config file

You never have to edit it (the TUI and the quick commands write it), but it is plain YAML, so you can keep it in your dotfiles and copy it to the next machine. It lives at `~/.config/kgear/config.yaml`.

```yaml
version: 1
binDir: ~/.local/bin              # optional; where the symlinks go
minAge: 3d                        # optional; see Minimum release age
clis:
  kubectl:  { pin: "1.34.2" }
  talosctl: { track: "1.11" }
  k9s:      { track: latest }
  helm:     { track: latest }
krew:
  plugins: [cnpg, neat, stern, tree, view-cert, virt, who-can]
helm:
  repos:
    jetstack: https://charts.jetstack.io
    cnpg:     https://cloudnative-pg.github.io/charts
  plugins:
    diff: https://github.com/databus23/helm-diff
```

The config is a wish list, not a removal list: something installed but missing from the config shows up as "installed, not in config" and is never removed by `sync` or apply. A typo (`kubctl`, `{track: banana}`) makes `sync` exit with code 2, naming the key, before it touches anything.

Editing it while the TUI is open is safe: the TUI never saves over a config that changed on disk since it loaded it. It says `config changed outside kgear; press r to reload`, and `r` loads the new config, asking first when you have unsaved changes.

The screen's own preferences (the theme `T` picked, `mouse: false` to start without the mouse, and whether the welcome was seen) live in `ui.yaml` next to it, so `sync` and older versions never see them.

| What | Default | Override |
|---|---|---|
| Config | `~/.config/kgear/config.yaml` | `XDG_CONFIG_HOME` |
| Screen preferences | `~/.config/kgear/ui.yaml` | `XDG_CONFIG_HOME` |
| Installed versions | `~/.local/share/kgear/tools/` | `XDG_DATA_HOME` |
| Active symlinks | `~/.local/bin/` | `binDir` in the config |
| Cache (release lists, downloads in progress) | `~/.cache/kgear/` | `XDG_CACHE_HOME` |
| Lock and last sync result | `~/.local/state/kgear/` | `XDG_STATE_HOME` |
| Krew | `~/.krew/` | `KREW_ROOT` |

macOS uses the same layout. Downloads go to a temporary directory under `~/.cache/kgear/tmp/`, never `/tmp`.

## How is this different from arkade, mise or aqua?

All three are good tools; kgear is narrower. It is for the person who runs `kubectl`, `helm` and `talosctl` every day and wants the workstation side managed from one screen, krew and helm included.

| | kgear | [arkade](https://github.com/alexellis/arkade) | [mise](https://mise.jdx.dev) | [aqua](https://aquaproj.github.io) |
|---|---|---|---|---|
| Interactive TUI | Yes | CLI | CLI | CLI |
| Krew plugins | Yes | Not a focus | Not a focus | Not a focus |
| Helm repos and plugins | Yes | Not a focus | Not a focus | Not a focus |
| Several versions side by side | Yes, callable as `tool-1-2-3` | Not a focus | Yes, per project | Yes, per project |
| Checksum verification | Every download, no opt-out | Not a focus | Depends on the backend | Yes |
| No root needed | Yes | Yes | Yes | Yes |

If you want per-project tool versions or tools far beyond Kubernetes, mise or aqua is the better fit. If you want a quick `arkade get` for a long list of CLIs, arkade does that well.

## Safety model

- **Checksums.** Every CLI download is verified against the sha256 its upstream project publishes before it is used; the installer and `self-update` check the release's `checksums.txt`.
- **No `sudo`.** Commands that need root, such as the ones `kgear takeover` prints, are only printed.
- **Where it writes.** Only to its own config, data, cache and state directories, the bin directory, and krew's and helm's own directories. It never overwrites a file in the bin directory that it does not own, and it edits the crontab only after you confirm.
- **Your cluster.** Read-only by construction: `kubectl version` and `talosctl version`, from the Health tab and `doctor` only.
- **Nothing happens behind your back.** The TUI changes nothing until you confirm, and `sync` never moves a pin or removes anything.

See [SECURITY.md](SECURITY.md) for how to report a vulnerability.

## Contributing

Issues and pull requests are welcome; the most common contribution is a new catalog entry. [CONTRIBUTING.md](CONTRIBUTING.md) covers building, testing and adding a tool. Changes are listed in [CHANGELOG.md](CHANGELOG.md).

## License

[MIT](LICENSE)
