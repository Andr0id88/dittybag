<img align="right" width="180" src="docs/kgear.svg" alt="A bag of Kubernetes gear">

# kgear

Your Kubernetes gear: install, pin, switch and keep current, from one TUI.

[![Release](https://img.shields.io/github/v/release/Andr0id88/kgear?include_prereleases&sort=semver)](https://github.com/Andr0id88/kgear/releases)
[![CI](https://img.shields.io/github/actions/workflow/status/Andr0id88/kgear/ci.yml?branch=main&label=CI)](https://github.com/Andr0id88/kgear/actions/workflows/ci.yml)
[![Go Report Card](https://goreportcard.com/badge/github.com/Andr0id88/kgear)](https://goreportcard.com/report/github.com/Andr0id88/kgear)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)
[![Platforms](https://img.shields.io/badge/platforms-linux%20%7C%20macOS-lightgrey)](#install)

<br clear="right">

![kgear demo: a first run with a starter set, ticking tools, pinning an older kubectl and applying the plan with parallel downloads](docs/demo.gif)

All your Kubernetes command-line gear in one bag.

```sh
curl -fsSL https://raw.githubusercontent.com/Andr0id88/kgear/main/install.sh | sh
```

Then run `kgear`, tick what you want and press `s`.

## What's new in 0.2

- **A new screen.** The tabs sit in a panel, rows are grouped into MANAGED, ON THIS SYSTEM and AVAILABLE, the header sums up what apply would do, and a details pane follows the cursor.
- **Health tab.** The `doctor` checks inside the TUI, the cron line on and off with one key, and the commands that retire old system copies, ready to copy.
- **Parallel downloads.** Three at a time, with a live progress bar per tool; `ctrl+c` cancels cleanly. `sync` downloads in parallel too, and its output stays the same.
- **More keys.** `u` updates within the major, `ctrl+z` undoes, `c` copies, `o` opens the web page, `A`/`N` tick or untick everything shown, `w` saves without installing, and the mouse works.
- **Quick commands.** `kgear use`, `install`, `remove`, `list` and `outdated` do one thing without the TUI.
- **Safer config handling.** The TUI never saves over a config that changed outside it (by `kgear use`, another kgear or an editor); `r` reloads it.

## Why

- **No more install scripts.** kubectl, helm, talosctl, k9s, krew plugins and helm repos usually live in a pile of shell scripts and crontab lines that quietly stop working. kgear replaces them with one screen and one config file.
- **Versions that match your clusters.** Pin a CLI, track a minor line or follow the latest release. Keep several versions side by side and call any of them by name (`talosctl-1-11-3`). `doctor` and the Health tab warn when kubectl or talosctl drifts from the cluster you talk to.
- **No root.** Everything lands in your home directory (`~/.local/bin`), every download is checked against the upstream sha256, and nothing ever runs `sudo`.

## Install

**One-liner** (Linux and macOS, amd64 and arm64):

```sh
curl -fsSL https://raw.githubusercontent.com/Andr0id88/kgear/main/install.sh | sh
```

Pin a version with `KGEAR_VERSION`: `curl -fsSL .../install.sh | KGEAR_VERSION=vX.Y.Z sh`.

It downloads the latest release into a temporary directory under `$HOME`, verifies it against the release's `checksums.txt` and installs `kgear` to `~/.local/bin`. It never uses `sudo` and never edits your shell startup files; if the bin dir is not on your PATH it prints the exact line to add. Two knobs:

| Variable | Default | Meaning |
|---|---|---|
| `KGEAR_VERSION` | latest release | Install a specific tag, e.g. `v0.1.0` |
| `KGEAR_BIN_DIR` | `~/.local/bin` | Where to put the binary |

```sh
curl -fsSL https://raw.githubusercontent.com/Andr0id88/kgear/main/install.sh | KGEAR_BIN_DIR="$HOME/bin" sh
```

**With Go** (1.27 or newer):

```sh
go install github.com/Andr0id88/kgear@latest
```

**Manual download:** grab `kgear_<version>_<os>_<arch>.tar.gz` from the [releases page](https://github.com/Andr0id88/kgear/releases), check it against `checksums.txt`, unpack it and put `kgear` somewhere on your PATH.

### macOS notes

- `~/.local/bin` is not on the PATH by default. Add it to `~/.zshrc`:

  ```sh
  export PATH="$HOME/.local/bin:$PATH"
  ```

  `kgear doctor` tells you when it is missing.
- Binaries fetched with `curl` (the one-liner, and every tool kgear installs) are not quarantined. If you downloaded the tarball with a browser, clear the quarantine flag once:

  ```sh
  xattr -d com.apple.quarantine ./kgear
  ```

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

### The screen

```
 kgear v0.2.0                                               4 in config · nothing to apply · last sync never · cron off
╭ CLIs 4 ── Krew plugins 0 ── Helm repos 0 ── Helm plugins 0 ── Health 3 ─────────┬────────────────────────────────────╮
│    TOOL          POLICY         INSTALLED        STATUS                         │ kubectl                            │
│ MANAGED 4                                                                       │ Kubernetes command-line client     │
│  ● k9s           latest         0.51.0           ✓ up to date                   │                                    │
│ ▌● kubectl       pinned 1.34.1  1.34.1           pinned · 1.37.3 available      │ policy    pinned to 1.34.1         │
│  ● stern         1.30.x         1.30.0           ✓ up to date                   │ status                             │
│  ● talosctl      1.11.x         1.11.6, 1.10.9   ✓ up to date                   │   pinned · 1.37.3 available        │
│ ON THIS SYSTEM 1                                                                │ active    1.34.1                   │
│  ○ helm          -              3.18.6 (system)  on PATH, not managed           │ on apply  no change                │
│ AVAILABLE 13                                                                    │ path      ~/.local/bin/kubectl     │
│  ○ argocd        -                               not installed                  │ homepage                           │
│  ○ cilium        -                               not installed                  │   https://kubernetes.io/docs/      │
│  ○ cmctl         -                               not installed                  │   reference/kubectl/               │
│  ○ flux          -                               not installed                  │                                    │
│  ○ kind          -                               not installed                  │                                    │
│  ○ kubeconform   -                               not installed                  │                                    │
│  ○ kubectx       -                               not installed                  │                                    │
│  ○ kubens        -                               not installed                  │                                    │
│  ○ kubeseal      -                               not installed                  │                                    │
│  ○ kustomize     -                               not installed                  │                                    │
│  ○ kyverno       -                               not installed                  │                                    │
│  ○ velero        -                               not installed                  │                                    │
╰─────────────────────────────────────────────────────────────────────────────────┴────────────────────── 1-17 of 18 ──╯
 Kubernetes command-line client
 space untick · enter versions · p policy · u update · / filter · r recheck · tab next tab · q quit · ? help
```

- **Header:** the version, then a summary: how many items are in the config, what apply would do (`2 updates · 1 to install · 1 to remove`, or `nothing to apply`; `checking…` while versions are looked up, `applying…` during an apply and its outcome, such as `14 changes`, on the result screen), the last sync and whether cron runs it. Less important parts give way on a narrow terminal.
- **Tabs** in the panel's top edge, each with a count: what is in the config, or on Health the checks that need a look. kgear opens on Home.
- **Groups.** CLIs are split into MANAGED (in the config or installed by kgear), ON THIS SYSTEM (a copy on your PATH that kgear does not manage) and AVAILABLE (the rest of the [catalog](#supported-tools)). Krew plugins are split into INSTALLED and AVAILABLE (the krew index, once krew is installed). Ticking or unticking never moves a row away from the cursor. `●` is ticked, `○` is not, and a `*` after the name marks a change you have not applied yet.
- **Details pane** on the right: what the row is, its policy and status, the active and other installed versions, what apply would do to it, its path and homepage, and any copy elsewhere on your PATH. Below 110 columns the pane is hidden and `i` opens it over the list. The screen fits 80x24, and on terminals wider than 150 columns it stays 150 wide and centred.
- **Message line** under the panel: the row's description, or the answer to the last key.

| Tab | What you manage |
|---|---|
| **Home** | Where kgear opens: five cards (tools, updates, health, cron, last sync) and up to five next steps; `enter` on a step goes where it says (the confirm screen, the row, the Health tab or the takeover commands) and never applies anything by itself |
| **CLIs** | The tools in the [catalog](#supported-tools), each with its own version policy |
| **Krew plugins** | Any plugin from the krew index (krew itself is installed for you when needed) |
| **Helm repos** | Repo name and URL; press `a` to add one |
| **Helm plugins** | Plugins by URL; press `a` to add one |
| **Health** | The [`doctor`](#kgear-doctor) checks, the cron line and old copies to retire; nothing to tick |

Nothing changes until you press `s` and confirm. Unticking something that is installed removes it on apply, after a confirmation that lists exactly what goes.

What the STATUS column of a CLI says:

| Status | Meaning |
|---|---|
| `✓ up to date` | The active version is what the policy wants |
| `↑ 1.11.5 available` | The policy allows a newer version; `s` installs it |
| `major 4.3.2 available` | Up to date within its major; a new major is only taken when you pick it in the picker |
| `✓ pinned` | Pinned, and nothing newer exists in its major |
| `pinned · 1.37.3 available` | Pinned, and its major has a newer release; `u` moves the pin there |
| `will install 0.51.0 to ~/.local/bin` | Ticked, not installed yet |
| `→ 1.10.7 on apply` | Apply switches to another version (a lower pin, say) |
| `on PATH, not managed` | Unticked; a copy outside kgear is on your PATH |
| `not managed: /home/you/.local/bin/kubectl` | A file kgear does not own is in the way; apply asks before moving it aside |
| `installed, not in config` | kgear has versions of it, but it is not ticked; nothing removes it unless you untick it this session |
| `removed on apply` | You unticked it; apply removes every managed version |
| `checking...` | Its releases are being looked up (a CLI just ticked), or an apply just changed it and kgear is looking at it again |
| `versions not checked, press r` | The release lookup did not run or failed |

### First run

Without a config, kgear first looks at what is already on the machine (CLIs on your PATH, krew plugins, helm repos and plugins) and ticks it, so the first screen shows your setup, not an empty list. A welcome card says what was found (`3 CLIs and 2 helm repos`) and what happens next; any key continues to the CLIs tab, where a reminder stays until the first apply or save. On an empty machine it ticks a starter set instead: kubectl, helm, k9s and kubectx. A CLI found outside kgear shows as `3.19.0 (system)` under INSTALLED; ticked, its status says `will install 3.19.2 to ~/.local/bin`. A CLI adopted on first run gets `track: "<its major.minor>"`, never `latest`, so the first sync cannot surprise you.

### Keys

The same list is on `?` inside the TUI.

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
| `enter` (`v`) | CLIs: open the version picker to pin an exact version |
| `enter` | Home: do the selected next step |
| `enter` | Health: turn the cron line on or off, or show the commands for old copies |
| `p` | Cycle the policy: latest, pinned to the active version, its minor line, latest |
| `u` `U` | Update within the major: a pin moves to the newest release of its major, a minor line to the newest minor (`U`: every ticked CLI) |
| `a` | Add a helm repo or plugin (on those tabs) |
| **View** | |
| `/` | Filter by name or description; `esc` clears |
| `i` | Details of the row, when the pane is hidden |
| `o` | Open the row's web page; without a browser the URL is shown and copied |
| `c` | Copy the binary's path, the repo or plugin URL, or a check's fix |
| `r` | Check again (versions and the local checks; on Health every check) and reload the config when it changed on disk |
| **Apply** | |
| `s` | Review and apply |
| `w` | Save the selection, install nothing (a later `s` or sync installs it) |
| **Other** | |
| `ctrl+z` `ctrl+y` | Undo, redo |
| `q` | Quit; asks first when there are unsaved changes |
| `?` | Help |
| `ctrl+c` | Quit; while applying, cancel |

The key bar at the bottom shows the keys that work on the current screen. `c` copies through the terminal (OSC 52), which also works over SSH in terminals that support it.

The mouse is on by default. It takes over the terminal's own text selection, so `kgear --no-mouse` (or `KGEAR_NO_MOUSE=1`) leaves the mouse to the terminal.

### Version picker and pinning

Press `enter` on a CLI to see its releases and pin an exact version (`ctrl+p` shows prereleases). Press `p` to cycle between the three policies:

```yaml
clis:
  kubectl:  { pin: "1.34.2" }   # exact; never moves
  talosctl: { track: "1.11" }   # patch releases within 1.11 only
  k9s:      { track: latest }   # newest stable, but never across a major
```

- Prereleases are never picked automatically.
- `track: latest` never jumps a major version (helm 3 to 4 changes the plugin model). A new major shows up as `major 4.3.2 available` and only happens when you pick it in the picker.
- `u` moves a pin or a minor line as far as its major allows and says what changed (`kubectl: 1.34.1 -> 1.37.3`); `ctrl+z` takes it back.

Every installed version stays callable. Besides the active `talosctl`, the bin dir gets one link per installed version:

```console
$ ls ~/.local/bin
kubectl  kubectl-1-32-9  kubectl-1-34-2  talosctl  talosctl-1-10-7  talosctl-1-11-3  talosctl-1-12-0-beta-1
$ talosctl-1-10-7 version --client --short
```

Versions live in `~/.local/share/kgear/tools/<tool>/<version>/`; the bin dir only holds symlinks. kgear never overwrites a file in the bin dir that it does not own: an existing `~/.local/bin/kubectl` shows up as `not managed`, and the TUI asks before moving it aside to `kubectl.pre-kgear`.

### Applying changes

`s` opens the review: what gets installed, switched, moved aside and removed, grouped, with removals in red. `y` saves the selection to the config and applies it; `n` goes back.

```
  Applying 14 changes

  ⠦ helm 4.3.2         ████████████░░░░░░░░░░░░░░░░░░░░░░░░░░░░  29%  6.0/20.4 MB
  ⠦ kubectl 1.37.1     █████░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░  12%  7.8/61.9 MB
  ⠦ k9s 0.51.0         ██░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░   4%  1.9/41.4 MB
  · kubeconform 0.8.0  install
  · kubectx 0.11.0     install
  · kubens 0.11.0      install
  · kubeseal 0.41.2    install

  0 of 14 done · 3 downloading · 14.5 MB/s · ctrl+c cancels
```

- **Three downloads at a time.** Each CLI gets a progress bar while it downloads, then `downloaded` once it is verified and waits for its turn; installs and switches still happen one by one, in plan order. One failed download does not stop the others.
- **`ctrl+c` cancels.** Downloads stop, nothing further runs, and a version is only moved into place once it is complete, so a cancel never leaves half a version behind. `ctrl+c` again quits at once.
- **The result** says how long it took and what happened (`Done in 13s: 14 changes, 0 failed`), lists failures with the reason, and after a cancel what did not run. Your selection is saved either way, so the next apply or sync picks up what is left. When old copies still shadow a tool you just installed, `t` shows how to retire them.

### Health tab

```
 kgear v0.2.0                                               4 in config · nothing to apply · last sync never · cron off
╭ CLIs 4 ── Krew plugins 0 ── Helm repos 0 ── Helm plugins 0 ── Health 4 ─────────┬────────────────────────────────────╮
│    CHECK           STATUS       DETAIL                                          │ completions                        │
│  ! cron            off          no kgear line in crontab                        │                                    │
│ NEEDS ATTENTION 3                                                               │ status    WARN                     │
│ ▌! completions     WARN         no completion for some tools in ~/.bashrc       │ detail                             │
│  ! last-sync       WARN         kgear sync has never run                        │   no completion for some tools in  │
│  ? kube-skew       UNREACHABLE  kubectl: exit status 1: The connection to the s…│   ~/.bashrc                        │
│ PASSING 6                                                                       │ fix                                │
│  ✓ config          OK           config loaded                                   │   add to ~/.bashrc: source         │
│  ✓ path-bin        OK           /home/you/.local/bin is on PATH                 │   <(kubectl completion bash);      │
│  ✓ path-krew       OK           krew not used                                   │   source <(talosctl completion     │
│  ✓ shadowed        OK           no managed binary is shadowed                   │   bash); source <(k9s completion   │
│  ✓ old-versioned   OK           no stray versioned binaries                     │   bash); source <(stern completion │
│  ✓ unmanaged       OK           no unmanaged files in the way                   │   bash)                            │
│                                                                                 │                                    │
╰─────────────────────────────────────────────────────────────────────────────────┴────────────────────────────────────╯
 fix: add to ~/.bashrc: source <(kubectl completion bash); source <(talosctl completion bash); source <(k9s completion…
 c copy fix · / filter · r run checks · tab next tab · q quit · ? help
```

The same checks as [`kgear doctor`](#kgear-doctor), worst first, with the details and fix of the row under the cursor in the pane. The checks that only read this machine run when the TUI starts; `r` runs them again. The cluster checks (`kube-skew`, `talos-skew`) never run on their own: only after the Health tab has been open for half a second, or when you press `r` on it. Until then they are listed as NOT CHECKED.

- **cron** is the first row. `enter` opens a confirm screen that shows the exact crontab line it adds (`kgear sync` on weekdays at 11:10) or removes; only `y` changes the crontab, and every other line stays as it is.
- **shadowed** and **old-versioned**: when either needs a look, `enter` opens the takeover screen with the commands that retire the old copies (the same as [`kgear takeover`](#moving-off-system-copies)). `c` copies them all; paste them in a shell. kgear never runs them itself.
- **`c`** on any other check copies its fix, or its detail when there is no fix.

### Quick commands

When you know what you want, five commands do it without the TUI, for example when hopping between clusters that need different `talosctl` versions. They act only on the tools you name, never on other pending changes, krew or helm, and never contact a cluster.

```console
$ kgear use talosctl 1.11
upgraded talosctl 1.10.9 -> 1.11.6
$ kgear install k9s stern@1.30
installed k9s 0.51.0
installed stern 1.30.0
$ kgear outdated
helm 3.19.2 (major 4.3.2 available)
kubectl 1.34.1 -> 1.34.2
```

| Command | What it does |
|---|---|
| `kgear use <tool> <version>` | Sets the policy and applies it: `1.11.3` pins, `1.11` follows patch releases of 1.11, `latest` tracks the newest release within the current major. A tool that is not in the config is added. The version must exist as a release. |
| `kgear install <tool>[@<version>]...` | Adds tools and installs them. A new tool tracks `latest`; a configured tool keeps its policy unless you give a version. Without a config it creates one holding only these tools. |
| `kgear remove <tool>...` | Lists the config entry, versions and links that will go, then asks. `--yes` skips the question; without a terminal `--yes` is required. Files kgear does not own are left alone. |
| `kgear list` | A table of `TOOL POLICY ACTIVE INSTALLED LATEST`. LATEST is the newest release the policy allows; for a pinned tool it shows the newest stable release of the same major, in parentheses, when that is newer than the pin. `--all` adds every catalog tool and marks copies outside kgear `(system)`. `--offline` skips the release lookup and the LATEST column. |
| `kgear outdated` | One line per tool whose policy now points at another version than the active one (or that is not installed yet), plus a note when a newer major exists. Pinned tools are not listed. |

`use`, `install` and `remove` take the same lock as `sync` and the TUI's apply. A file in the bin dir that kgear does not own stops `use` and `install`: open `kgear` to take it over, or pass `--take-over` to move it aside to `<file>.pre-kgear`. They read the config again once they hold the lock, so a change saved in the meantime (by the TUI, another command or an editor) is kept; `remove` asks before it takes the lock and stops if what would go changed while it asked. The config is saved right before the change runs, so when a download fails or you press ctrl+c the new policy stays: the command names the tools that did not get there, and rerunning it or the next sync installs them. These commands do not count as a sync: the last-sync record stays the one `sync` wrote. Exit codes: 0 ok, 1 a lookup or change failed, 2 a bad tool or version, or the config missing or invalid, 3 another kgear is running.

### `kgear sync` from cron

`kgear sync` applies the config without asking: it installs what is missing, updates CLIs that track a minor line or latest, upgrades krew and its plugins, runs `helm repo update` and updates helm plugins. It **never** moves a pinned CLI and **never** removes anything.

It is built for cron: no prompts, no colour, one line per change on stdout, errors on stderr. Downloads run three at a time, but the lines come out in plan order, the same as before.

```console
$ kgear sync
upgraded talosctl 1.11.3 -> 1.11.5
upgraded krew plugin stern 1.31.0 -> 1.32.0
helm 4.3.2 available (major update, pick it in the TUI)
```

Add a weekday crontab entry (11:10, Monday to Friday) for the binary you run it with, here or with `enter` on the Health tab's cron row:

```console
$ kgear cron install
add:     10 11 * * 1-5 /home/you/.local/bin/kgear sync # kgear
Update your crontab? [y/N] y
crontab updated
```

`kgear cron remove` takes it out again. Both only touch the line marked `# kgear`; `cron install --yes` skips the question.

| Exit code | Meaning |
|---|---|
| `0` | Everything is in place |
| `1` | One or more items failed (network, checksum, GitHub rate limit, ...) |
| `2` | Config file missing or invalid |
| `3` | Another kgear is changing things right now (sync, an apply in the TUI and the quick commands share one lock) |

GitHub release lists are cached with ETags. If you hit the anonymous rate limit, set `GITHUB_TOKEN` (or `GH_TOKEN`), or log in with `gh`: kgear picks up `gh auth token` on its own.

### `kgear doctor`

A read-only health check. Every line is OK, WARN, FAIL or UNREACHABLE, with a one-line fix where there is one. A read that fails (an unreachable cluster, a `crontab -l` error) is reported as UNREACHABLE, never as OK. A machine without crontab, or a crontab without the kgear line, is a WARN.

```console
$ kgear doctor
OK           config         config loaded
OK           path-bin       /home/you/.local/bin is on PATH
FAIL         path-krew      /home/you/.krew/bin is not on PATH
  fix: add to ~/.bashrc: export PATH="$HOME/.krew/bin:$PATH"
WARN         shadowed       shadowed by /usr/bin/kubectl
  fix: run kgear takeover
OK           old-versioned  no stray versioned binaries
WARN         completions    no completion for some tools in ~/.bashrc
  fix: add to ~/.bashrc: source <(talosctl completion bash)
OK           cron           crontab runs /home/you/.local/bin/kgear
OK           last-sync      last sync 2026-11-27 11:10
OK           unmanaged      no unmanaged files in the way
WARN         kube-skew      client v1.34.2, server v1.31.4
  fix: pin kubectl to the server minor in the kgear config: kubectl: {track: "1.31"}
UNREACHABLE  talos-skew     context deadline exceeded
```

The same checks fill the TUI's [Health tab](#health-tab). The checks: bin dir and `~/.krew/bin` on PATH, managed binaries shadowed by others earlier on PATH, leftover versioned binaries it does not manage, shell completions (bash and zsh), the cron line and whether its binary still exists, the last sync result and age, unmanaged files in the way, and version skew against the current kube context and Talos cluster. Cluster access is read-only by construction: the only commands it runs against a cluster are `kubectl version` and `talosctl version`. Exit code 1 when a check fails.

### Moving off system copies

A kubectl in `/usr/local/bin` or a distro package of k9s keeps shadowing the copy kgear manages. `kgear takeover` prints the commands that retire them, grouped so one copy-paste works. It only prints: kgear never runs `sudo` or removes a file it does not own, so it stays safe on locked-down hosts and from cron.

```console
$ kgear takeover
# kgear manages these now; remove the old copies so they stop shadowing it.

# 1. Manual installs
sudo rm /usr/local/bin/helm /usr/local/bin/kubectl /usr/local/bin/talosctl \
        /usr/local/bin/talosctl-1-12-2

# 2. Package-managed copies
# k9s: /usr/bin/k9s
# yq: /usr/bin/yq
sudo dnf remove k9s yq

# 3. Optional: older copies that no longer shadow kgear (only needed if nothing else uses them)
sudo rm /usr/local/bin/talosctl-1-12-1

# Afterwards, `kgear doctor` should show no shadowed binaries.
```

Only tools whose managed link works are listed, so nothing is suggested for removal before its replacement is in place. Owners are found with `rpm -qf`, `dpkg -S` or the Homebrew prefix (`brew uninstall`, no sudo; `rpm-ostree uninstall` on rpm-ostree systems); each package line says which files it owns and warns when the package holds more than the tool. Files no package owns get `rm`, with `sudo` only when you cannot write to their directory. When the owner cannot be determined, the commands are printed commented out with the reason, for you to check. That includes snap and Nix paths, and on Linux without rpm or dpkg every file outside `/usr/local` and your home directory. Copies later on PATH than kgear's bin dir no longer shadow anything and are listed as optional. When the bin dir would still lose on PATH afterwards, a last step adds the PATH line for your shell. In the TUI the same commands are one key away: `enter` on the Health tab's shadowed or old-versioned row, or `t` on the result screen after an apply, shows them and `c` copies them. When you quit the TUI while old copies still shadow managed tools, it prints a one-line reminder to run `kgear takeover`. Exit codes: 0 printed or nothing to do, 1 a directory on PATH could not be read (the rest is still printed), 2 config missing or invalid.

### `kgear cleanup`

Removes installed CLI versions you no longer use. It keeps the active version, the pinned version and the newest version older than the active one (for a quick rollback).

```console
$ kgear cleanup --dry-run
kubectl 1.30.4
talosctl 1.9.5
dry run: 2 versions would be removed
```

Without `--dry-run` it lists the same versions and asks before removing them; `--yes` skips the question.

### `kgear self-update`

Downloads the latest release for your OS and architecture, verifies it against `checksums.txt` and replaces the running binary in place. `kgear version` prints the version, commit and build date.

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

Editing it while the TUI is open is safe: the TUI never saves over a config that changed on disk since it loaded it (by `kgear use`, another kgear or an editor). Instead it says `config changed outside kgear; press r to reload`, and `r` loads the new config, asking first when you have unsaved changes.

| What | Default | Override |
|---|---|---|
| Config | `~/.config/kgear/config.yaml` | `XDG_CONFIG_HOME` |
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

## Contributing

Issues and pull requests are welcome. The most common contribution is a new catalog entry.

1. Add the tool to [`internal/catalog/catalog.yaml`](internal/catalog/catalog.yaml):

   ```yaml
   - name: kubeconform
     description: Kubernetes manifest validator
     homepage: https://github.com/yannh/kubeconform
     repo: yannh/kubeconform                      # GitHub repo with the releases
     asset: kubeconform-{{.OS}}-{{.Arch}}.tar.gz   # release asset name
     archive: tar.gz                               # none, tar.gz or zip
     binPath: kubeconform                          # path of the binary inside the archive
     checksum:
       file: CHECKSUMS                             # sums file in the release; or url: for a per-asset sum
     versionArgs: [-v]                             # how to ask the binary for its version
   ```

   Use `osMap` and `archMap` when upstream spells platforms differently, `url` when the assets are not on GitHub releases, and `unsupported` for a platform upstream does not build. Every entry needs a checksum source: a tool without published checksums cannot go in.
2. Run `go test ./internal/catalog/...`. It checks that every entry has a checksum source and renders for linux and darwin on amd64 and arm64.
3. Run `go generate ./...` to refresh the [supported tools](#supported-tools) table in this README. CI fails when the table is stale.
4. Before opening the pull request: `go test ./... && go vet ./...`.

## License

[MIT](LICENSE)
