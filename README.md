<img align="right" width="180" src="docs/dittybag.svg" alt="A ditty bag">

# dittybag

Your ditty bag of Kubernetes tools: install, pin, switch and keep current, from one TUI.

[![Release](https://img.shields.io/github/v/release/Andr0id88/dittybag?include_prereleases&sort=semver)](https://github.com/Andr0id88/dittybag/releases)
[![CI](https://img.shields.io/github/actions/workflow/status/Andr0id88/dittybag/ci.yml?branch=main&label=CI)](https://github.com/Andr0id88/dittybag/actions/workflows/ci.yml)
[![Go Report Card](https://goreportcard.com/badge/github.com/Andr0id88/dittybag)](https://goreportcard.com/report/github.com/Andr0id88/dittybag)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)
[![Platforms](https://img.shields.io/badge/platforms-linux%20%7C%20macOS-lightgrey)](#install)

<br clear="right">

![dittybag demo: ticking tools, pinning a talosctl version and applying the plan](docs/demo.gif)

Every sailor keeps a ditty bag. This is yours for Kubernetes.

```sh
curl -fsSL https://raw.githubusercontent.com/Andr0id88/dittybag/main/install.sh | sh
```

Then run `dittybag`, tick what you want and press `s`.

## Why

A ditty bag is the small canvas bag a sailor keeps their personal tools in.

- **No more install scripts.** kubectl, helm, talosctl, k9s, krew plugins and helm repos usually live in a pile of shell scripts and crontab lines that quietly stop working. dittybag replaces them with one screen and one config file.
- **Versions that match your clusters.** Pin a CLI, track a minor line or follow the latest release. Keep several versions side by side and call any of them by name (`talosctl-1-11-3`). `doctor` warns when kubectl or talosctl drifts from the cluster you talk to.
- **No root.** Everything lands in your home directory (`~/.local/bin`), every download is checked against the upstream sha256, and nothing ever runs `sudo`.

## Install

**One-liner** (Linux and macOS, amd64 and arm64):

```sh
curl -fsSL https://raw.githubusercontent.com/Andr0id88/dittybag/main/install.sh | sh
```

Pin a version with `DITTYBAG_VERSION`: `curl -fsSL .../install.sh | DITTYBAG_VERSION=vX.Y.Z sh`.

It downloads the latest release into a temporary directory under `$HOME`, verifies it against the release's `checksums.txt` and installs `dittybag` to `~/.local/bin`. It never uses `sudo` and never edits your shell startup files; if the bin dir is not on your PATH it prints the exact line to add. Two knobs:

| Variable | Default | Meaning |
|---|---|---|
| `DITTYBAG_VERSION` | latest release | Install a specific tag, e.g. `v0.1.0` |
| `DITTYBAG_BIN_DIR` | `~/.local/bin` | Where to put the binary |

```sh
curl -fsSL https://raw.githubusercontent.com/Andr0id88/dittybag/main/install.sh | DITTYBAG_BIN_DIR="$HOME/bin" sh
```

**With Go** (1.27 or newer):

```sh
go install github.com/Andr0id88/dittybag@latest
```

**Manual download:** grab `dittybag_<version>_<os>_<arch>.tar.gz` from the [releases page](https://github.com/Andr0id88/dittybag/releases), check it against `checksums.txt`, unpack it and put `dittybag` somewhere on your PATH.

### macOS notes

- `~/.local/bin` is not on the PATH by default. Add it to `~/.zshrc`:

  ```sh
  export PATH="$HOME/.local/bin:$PATH"
  ```

  `dittybag doctor` tells you when it is missing.
- Binaries fetched with `curl` (the one-liner, and every tool dittybag installs) are not quarantined. If you downloaded the tarball with a browser, clear the quarantine flag once:

  ```sh
  xattr -d com.apple.quarantine ./dittybag
  ```

### Shell completion

`dittybag completion <shell>` prints a completion script. It completes tool names, and for `dittybag use` the version: installed versions, the minor lines from the last release lookup and `latest`. Completion reads only local files and never waits for the network.

```sh
# zsh, in ~/.zshrc (after compinit)
source <(dittybag completion zsh)

# bash, in ~/.bashrc (needs the bash-completion package)
source <(dittybag completion bash)

# fish
dittybag completion fish > ~/.config/fish/completions/dittybag.fish
```

## Tour

### Four tabs, one plan

```
 dittybag                                      tab switch · space toggle · s apply · ? help
  CLIs 4   Krew plugins 3   Helm repos 2   Helm plugins 1
 ───────────────────────────────────────────────────────────────────────────────────────────
      TOOL        POLICY          INSTALLED          STATUS
  [x] helm        latest          3.19.2             major 4.3.2 available
  [x] k9s         latest          0.51.0             ✓ up to date
  [x] kubectl     pinned 1.34.2   1.34.2, 1.32.9     ✓ up to date
  [x] talosctl    1.11.x          1.11.3, 1.10.7     ↑ 1.11.5 available
  [ ] argocd      -                                  not installed
 ───────────────────────────────────────────────────────────────────────────────────────────
  1 to update · s apply · last sync 2h ago
```

| Tab | What you manage |
|---|---|
| **CLIs** | The tools in the [catalog](#supported-tools), each with its own version policy |
| **Krew plugins** | Any plugin from the krew index (krew itself is installed for you when needed) |
| **Helm repos** | Repo name and URL; press `a` to add one |
| **Helm plugins** | Plugins by URL; press `a` to add one |

Keys: `tab` or `1`-`4` switch tabs, `space` ticks, `/` filters, `enter` opens the version picker, `p` cycles the policy, `r` checks versions again (and reloads the config when another dittybag or an editor changed it), `s` reviews the plan, `?` shows help. Nothing changes until you press `s` and confirm. Unticking something that is installed removes it on apply, after a confirmation that lists exactly what goes.

On the first run dittybag looks at what is already on the machine (CLIs on your PATH, krew plugins, helm repos and plugins) and ticks it, so the first screen shows your setup, not an empty list. On an empty machine it ticks a starter set: kubectl, helm, k9s and kubectx. A CLI found outside dittybag shows as `3.19.0 (system)` under INSTALLED; ticked, its status says `will install 3.19.2 to ~/.local/bin`, and unticked it reads `on PATH, not managed`. The footer counts what apply would install, update and remove.

### Version picker and pinning

Press `enter` on a CLI to see its releases and pin an exact version (`ctrl+p` shows prereleases). Press `p` to cycle between the three policies:

```yaml
clis:
  kubectl:  { pin: "1.34.2" }   # exact; never moves
  talosctl: { track: "1.11" }   # patch releases within 1.11 only
  k9s:      { track: latest }   # newest stable, but never across a major
```

- Prereleases are never picked automatically.
- `track: latest` never jumps a major version (helm 3 to 4 changes the plugin model). A new major shows up as "major update available" and only happens when you pick it in the TUI.
- A CLI adopted on first run gets `track: "<its major.minor>"`, never `latest`, so the first sync cannot surprise you.

Every installed version stays callable. Besides the active `talosctl`, the bin dir gets one link per installed version:

```console
$ ls ~/.local/bin
kubectl  kubectl-1-32-9  kubectl-1-34-2  talosctl  talosctl-1-10-7  talosctl-1-11-3  talosctl-1-12-0-beta-1
$ talosctl-1-10-7 version --client --short
```

Versions live in `~/.local/share/dittybag/tools/<tool>/<version>/`; the bin dir only holds symlinks. dittybag never overwrites a file in the bin dir that it does not own: an existing `~/.local/bin/kubectl` shows up as unmanaged, and the TUI asks before moving it aside to `kubectl.pre-dittybag`.

### Quick commands

When you know what you want, five commands do it without the TUI, for example when hopping between clusters that need different `talosctl` versions. They act only on the tools you name, never on other pending changes, krew or helm, and never contact a cluster.

```console
$ dittybag use talosctl 1.11
upgraded talosctl 1.10.7 -> 1.11.5
$ dittybag install k9s stern@1.30
installed k9s 0.50.18
installed stern 1.30.0
$ dittybag outdated
helm 3.19.2 (major 4.0.1 available)
kubectl 1.34.1 -> 1.34.2
```

| Command | What it does |
|---|---|
| `dittybag use <tool> <version>` | Sets the policy and applies it: `1.11.3` pins, `1.11` follows patch releases of 1.11, `latest` tracks the newest release within the current major. A tool that is not in the config is added. The version must exist as a release. |
| `dittybag install <tool>[@<version>]...` | Adds tools and installs them. A new tool tracks `latest`; a configured tool keeps its policy unless you give a version. Without a config it creates one holding only these tools. |
| `dittybag remove <tool>...` | Lists the config entry, versions and links that will go, then asks. `--yes` skips the question; without a terminal `--yes` is required. Files dittybag does not own are left alone. |
| `dittybag list` | A table of `TOOL POLICY ACTIVE INSTALLED LATEST`. LATEST is the newest release the policy allows; for a pinned tool it only shows a newer patch of the same minor, in parentheses. `--all` adds every catalog tool and marks copies outside dittybag `(system)`. `--offline` skips the release lookup and the LATEST column. |
| `dittybag outdated` | One line per tool whose policy now points at another version than the active one, plus a note when a newer major exists. Pinned tools are not listed. |

`use`, `install` and `remove` take the same lock as `sync` and the TUI. A file in the bin dir that dittybag does not own stops `use` and `install`: open `dittybag` to take it over, or pass `--take-over` to move it aside to `<file>.pre-dittybag`. They read the config again once they hold the lock, so a change saved in the meantime (by the TUI, another command or an editor) is kept; `remove` asks before it takes the lock and stops if what would go changed while it asked. The config is saved right before the change runs, so when a download fails or you press ctrl+c the new policy stays: the command names the tools that did not get there, and rerunning it or the next sync installs them. These commands do not count as a sync: the last-sync record stays the one `sync` wrote. Exit codes: 0 ok, 1 a lookup or change failed, 2 a bad tool or version, or the config missing or invalid, 3 another dittybag is running.

### `dittybag sync` from cron

`dittybag sync` applies the config without asking: it installs what is missing, updates CLIs that track a minor line or latest, upgrades krew and its plugins, runs `helm repo update` and updates helm plugins. It **never** moves a pinned CLI and **never** removes anything.

It is built for cron: no prompts, no colour, one line per change on stdout, errors on stderr.

```console
$ dittybag sync
upgraded talosctl 1.11.3 -> 1.11.5
upgraded krew plugin stern 1.31.0 -> 1.32.0
helm 4.3.2 available (major update, pick it in the TUI)
```

Add a weekday crontab entry (11:10, Monday to Friday) for the binary you run it with:

```console
$ dittybag cron install
add:     10 11 * * 1-5 /home/you/.local/bin/dittybag sync # dittybag
Update your crontab? [y/N] y
crontab updated
```

`dittybag cron remove` takes it out again. Both only touch the line marked `# dittybag`; `cron install --yes` skips the question.

| Exit code | Meaning |
|---|---|
| `0` | Everything is in place |
| `1` | One or more items failed (network, checksum, GitHub rate limit, ...) |
| `2` | Config file missing or invalid |
| `3` | Another dittybag is already running (the TUI and sync share a lock) |

GitHub release lists are cached with ETags. If you hit the anonymous rate limit, set `GITHUB_TOKEN` (or `GH_TOKEN`), or log in with `gh`: dittybag picks up `gh auth token` on its own.

### `dittybag doctor`

A read-only health check. Every line is OK, WARN, FAIL or UNREACHABLE, with a one-line fix where there is one. A read that fails (an unreachable cluster, a `crontab -l` error) is reported as UNREACHABLE, never as OK. A machine without crontab, or a crontab without the dittybag line, is a WARN.

```console
$ dittybag doctor
OK           config         config loaded
OK           path-bin       /home/you/.local/bin is on PATH
FAIL         path-krew      /home/you/.krew/bin is not on PATH
  fix: add to ~/.bashrc: export PATH="$HOME/.krew/bin:$PATH"
WARN         shadowed       shadowed by /usr/bin/kubectl
  fix: run dittybag takeover
OK           old-versioned  no stray versioned binaries
WARN         completions    no completion for some tools in ~/.bashrc
  fix: add to ~/.bashrc: source <(talosctl completion bash)
OK           cron           crontab runs /home/you/.local/bin/dittybag
OK           last-sync      last sync 2026-11-27 11:10
OK           unmanaged      no unmanaged files in the way
WARN         kube-skew      client v1.34.2, server v1.31.4
  fix: pin kubectl to the server minor in the dittybag config: kubectl: {track: "1.31"}
UNREACHABLE  talos-skew     context deadline exceeded
```

The checks: bin dir and `~/.krew/bin` on PATH, managed binaries shadowed by others earlier on PATH, leftover versioned binaries it does not manage, shell completions (bash and zsh), the cron line and whether its binary still exists, the last sync result and age, unmanaged files in the way, and version skew against the current kube context and Talos cluster. Cluster access is read-only by construction: the only commands it runs against a cluster are `kubectl version` and `talosctl version`. Exit code 1 when a check fails.

### Moving off system copies

A kubectl in `/usr/local/bin` or a distro package of k9s keeps shadowing the copy dittybag manages. `dittybag takeover` prints the commands that retire them, grouped so one copy-paste works. It only prints: dittybag never runs `sudo` or removes a file it does not own, so it stays safe on locked-down hosts and from cron.

```console
$ dittybag takeover
# dittybag manages these now; remove the old copies so they stop shadowing it.

# 1. Manual installs
sudo rm /usr/local/bin/helm /usr/local/bin/kubectl /usr/local/bin/talosctl \
        /usr/local/bin/talosctl-1-12-2

# 2. Package-managed copies
# k9s: /usr/bin/k9s
# yq: /usr/bin/yq
sudo dnf remove k9s yq

# 3. Optional: older copies that no longer shadow dittybag (only needed if nothing else uses them)
sudo rm /usr/local/bin/talosctl-1-12-1

# Afterwards, `dittybag doctor` should show no shadowed binaries.
```

Only tools whose managed link works are listed, so nothing is suggested for removal before its replacement is in place. Owners are found with `rpm -qf`, `dpkg -S` or the Homebrew prefix (`brew uninstall`, no sudo; `rpm-ostree uninstall` on rpm-ostree systems); each package line says which files it owns and warns when the package holds more than the tool. Files no package owns get `rm`, with `sudo` only when you cannot write to their directory. When the owner cannot be determined, the commands are printed commented out with the reason, for you to check. That includes snap and Nix paths, and on Linux without rpm or dpkg every file outside `/usr/local` and your home directory. Copies later on PATH than dittybag's bin dir no longer shadow anything and are listed as optional. When the bin dir would still lose on PATH afterwards, a last step adds the PATH line for your shell. After an apply, the TUI says when old copies still shadow managed tools. Exit codes: 0 printed or nothing to do, 1 a directory on PATH could not be read (the rest is still printed), 2 config missing or invalid.

### `dittybag cleanup`

Removes installed CLI versions you no longer use. It keeps the active version, the pinned version and the newest version older than the active one (for a quick rollback).

```console
$ dittybag cleanup --dry-run
kubectl 1.30.4
talosctl 1.9.5
dry run: 2 versions would be removed
```

Without `--dry-run` it lists the same versions and asks before removing them; `--yes` skips the question.

### `dittybag self-update`

Downloads the latest release for your OS and architecture, verifies it against `checksums.txt` and replaces the running binary in place. `dittybag version` prints the version, commit and build date.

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

You never have to edit it (the TUI writes it), but it is plain YAML, so you can keep it in your dotfiles and copy it to the next machine. It lives at `~/.config/dittybag/config.yaml`.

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

| What | Default | Override |
|---|---|---|
| Config | `~/.config/dittybag/config.yaml` | `XDG_CONFIG_HOME` |
| Installed versions | `~/.local/share/dittybag/tools/` | `XDG_DATA_HOME` |
| Active symlinks | `~/.local/bin/` | `binDir` in the config |
| Cache (release lists, downloads in progress) | `~/.cache/dittybag/` | `XDG_CACHE_HOME` |
| Lock and last sync result | `~/.local/state/dittybag/` | `XDG_STATE_HOME` |
| Krew | `~/.krew/` | `KREW_ROOT` |

macOS uses the same layout. Downloads go to a temporary directory under `~/.cache/dittybag/tmp/`, never `/tmp`.

## How is this different from arkade, mise or aqua?

All three are good tools; dittybag is narrower. It is for the person who runs `kubectl`, `helm` and `talosctl` every day and wants the workstation side managed from one screen, krew and helm included.

| | dittybag | [arkade](https://github.com/alexellis/arkade) | [mise](https://mise.jdx.dev) | [aqua](https://aquaproj.github.io) |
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
