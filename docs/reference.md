# Command reference

[Back to README](../README.md) · [TUI guide](tui-guide.md)

Command behavior, automation, diagnostics and maintenance. For configuration and file locations, see the [README](../README.md#config-file).

- [Quick commands](#quick-commands)
- [Export and import](#export-and-import)
- [Keeping tools current](#keeping-tools-current)
- [Minimum release age](#minimum-release-age)
- [Doctor](#kgear-doctor)
- [Moving off system copies](#moving-off-system-copies)
- [Cleanup](#kgear-cleanup)
- [Self-update](#kgear-self-update)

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
| `kgear completion <shell>` | Prints a [completion script](../README.md#shell-completion) for bash, zsh, fish or PowerShell. |

`use`, `install` and `remove` take the same lock as `sync` and the TUI's apply, and read the config again once they hold it, so a change saved in the meantime (by the TUI, another command or an editor) is kept. A file in the bin dir that kgear does not own stops `use` and `install`: open `kgear` to take it over, or pass `--take-over` to move it aside to `<file>.pre-kgear`. The config is saved right before the change runs, so when a download fails or you press `ctrl+c` the new policy stays and the next run or sync finishes the job. These commands do not count as a sync.

Exit codes: `0` ok, `1` a lookup or change failed, `2` a bad tool or version, or the config missing or invalid, `3` another kgear is running.

## Export and import

`kgear export > setup.yaml` writes the saved selection as YAML. It preserves exact pins, tracking policies, `minAge`, krew selections and Helm repository/plugin URLs. It omits `binDir`, so an old machine's path is not carried to a new one. Unsaved TUI changes are not exported; press `w` first.

`kgear import setup.yaml` validates the file, shows the merged selection and asks before saving. Existing entries remain; imported policies and URLs replace entries with the same name. Krew selections are combined. A nonzero imported `minAge` replaces the local setting; otherwise the local setting stays. The destination's `binDir` always stays. Missing kubectl or Helm config entries are added when imported plugins or repositories need them.

- `--dry-run` shows the merge without saving.
- `--yes` saves without a prompt and is required without an interactive terminal.
- Import never installs or removes tools. Run `kgear` and press `s` to review the installation plan, or use `kgear import setup.yaml --yes && kgear sync` for an unattended restore.
- Import uses the same write lock as apply and sync. If another process changes the config during review, import stops and asks you to run it again.
- A Helm plugin without a source URL cannot be restored. Export and import report its name so you can fill in its URL in `config.yaml`.
- The file contains configuration, not a binary or credential backup. Tracking policies resolve on the destination, so pin releases when exact versions matter. Repository and plugin URLs are preserved as written; review the file before sharing it.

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
- In the TUI the same commands are one key away (`enter` on Health's shadowed or old-versioned row, or `enter` / `t` after an apply), `c` copies only runnable commands, excluding comments and unknown-owner suggestions. After running them, `r` checks again. `esc` lets you finish later, and quitting the TUI prints a one-line reminder while old copies remain.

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
