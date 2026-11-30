<p align="center">
  <img src="docs/kgear-logo.png" width="640" alt="kgear: a blue ship’s wheel with a terminal prompt">
</p>

# kgear

**Your Kubernetes tools, managed from one terminal UI.**

Install, pin and switch CLI versions. Keep krew plugins, Helm repositories and Helm plugins current, with one config file.

[![Release](https://img.shields.io/github/v/release/Andr0id88/kgear?include_prereleases&sort=semver)](https://github.com/Andr0id88/kgear/releases)
[![CI](https://img.shields.io/github/actions/workflow/status/Andr0id88/kgear/ci.yml?branch=main&label=CI)](https://github.com/Andr0id88/kgear/actions/workflows/ci.yml)
[![Go Report Card](https://goreportcard.com/badge/github.com/Andr0id88/kgear)](https://goreportcard.com/report/github.com/Andr0id88/kgear)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)
[![Platforms](https://img.shields.io/badge/platforms-linux%20%7C%20macOS-lightgrey)](#install)

[Install](#install) · [Quick start](#quick-start) · [Commands](#quick-commands) · [Supported tools](#supported-tools) · [Configuration](#config-file) · [Move to a new machine](#move-to-a-new-machine) · [Documentation](#documentation)

![kgear demo: selecting tools, pinning a version, applying changes and exploring the Home tab and themes](docs/demo.gif)

## Why kgear

- **One place for your Kubernetes tools.** Manage kubectl, Helm, talosctl, k9s and the rest of the catalog alongside krew and Helm plugins.
- **Versions side by side.** Pin an exact release, follow a minor line or track the latest stable release within a major. Every installed version stays callable by name, such as `kubectl-1-34-2`.
- **Review before applying.** See what will be installed, switched or removed. Downloads are verified against upstream checksums, and kgear never runs `sudo`.
- **Updates on your schedule.** Apply the saved config with `kgear sync`, or schedule it with cron. Pinned tools stay pinned.

## Install

Supports **Linux and macOS**, on **amd64 and arm64**.

```sh
curl -fsSL https://raw.githubusercontent.com/Andr0id88/kgear/main/install.sh | sh
```

The installer downloads the latest release into a temporary directory under `$HOME`, verifies it against the release's `checksums.txt` and installs `kgear` to `~/.local/bin`. If no stable release exists, the installer picks the newest prerelease. It never uses `sudo` and never edits your shell startup files; if the bin dir is not on your PATH it prints the line to add.

| Variable | Default | Meaning |
|---|---|---|
| `KGEAR_VERSION` | latest release | Install a specific tag, e.g. `vX.Y.Z` |
| `KGEAR_BIN_DIR` | `~/.local/bin` | Where to put the binary |

```sh
# Install a specific release (replace vX.Y.Z with a release tag)
curl -fsSL https://raw.githubusercontent.com/Andr0id88/kgear/main/install.sh | KGEAR_VERSION=vX.Y.Z sh

# Choose a different install directory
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

<details>
<summary>Shell completion</summary>

<a id="shell-completion"></a>

`kgear completion <shell>` prints a completion script. It completes tool names, and for `kgear use` the version: installed versions, the minor lines from the last release lookup and `latest`. Completion reads only local files and never waits for the network.

```sh
# zsh, in ~/.zshrc (after compinit)
source <(kgear completion zsh)

# bash, in ~/.bashrc (needs the bash-completion package)
source <(kgear completion bash)

# fish
kgear completion fish > ~/.config/fish/completions/kgear.fish
```

</details>

## Quick start

After installing, run:

```sh
kgear
```

1. **Choose your tools.** On first run, kgear detects existing tools and selects them. On an empty machine it selects kubectl, Helm, k9s and kubectx. Press any key to dismiss the welcome card.
2. **Set versions.** Use `space` to select or deselect a tool. Press `enter` on a CLI to choose an exact version, or `p` to cycle its policy.
3. **Review and apply.** Press `s` to see the plan, then `y` to save and apply it. Use `w` to save your selection without installing anything.

The six tabs cover **Home**, **CLIs**, **Krew plugins**, **Helm repos**, **Helm plugins** and **Health**. Switch with `tab`, filter with `/`, and press `?` for help. `T` cycles through the built-in themes.

After installation, **enter** continues to handover if old copies still take precedence on PATH. Review the commands, press `c` to copy only the commands, run them in your shell, then press `r` to recheck. `esc` lets you finish later.

To add a Helm repository, open **Helm repos** and press `a`, enter its name and URL, then press `s` to review and apply. Helm is selected automatically if needed. On a machine without krew, the **Krew plugins** tab offers `enter` to select setup; `s` reviews installation before plugins are listed.

See the [TUI guide](docs/tui-guide.md) for the full walkthrough, status meanings and key bindings.

## Quick commands

Use the CLI directly when you already know what you want:

```sh
kgear install kubectl helm k9s
kgear use kubectl 1.34.2        # pin an exact release
kgear use talosctl 1.13        # follow patch releases in this minor line
kgear list                    # show policies and installed versions
kgear outdated                # show pending policy updates
```

| Command | Purpose |
|---|---|
| `kgear` | Open the TUI |
| `kgear install <tool>[@<version>]...` | Add and install tools |
| `kgear use <tool> <version>` | Pin, track or switch a tool version |
| `kgear remove <tool>...` | Review and remove managed tools |
| `kgear list` | List tools; `--offline` skips release lookups |
| `kgear outdated` | Show updates allowed by the configured policies |
| `kgear sync` | Apply the config without prompts |
| `kgear doctor` | Check local setup and cluster version compatibility |
| `kgear takeover` | Print commands to retire old system copies |
| `kgear cleanup` | Review and remove unused versions |
| `kgear cron install` / `kgear cron remove` | Add or remove the scheduled sync |
| `kgear self-update` | Update kgear itself |
| `kgear export` | Write a portable setup file to stdout |
| `kgear import <file>` | Review and merge a setup file without installing tools |
| `kgear version` | Print version and build information |
| `kgear completion <shell>` | Generate shell completions |

See the [command reference](docs/reference.md) for options, examples, exit codes and recovery behavior. Use `kgear <command> --help` for command-specific help.

## Move to a new machine

Export your saved selection:

```sh
kgear export > setup.yaml
```

Install kgear on the new machine, copy the file over, then import and review:

```sh
kgear import setup.yaml
kgear
```

Press `s` in the TUI to review installation. Import keeps existing tools and the destination's install path; matching tool policies and URLs use the imported values. It does not install or remove anything. `--dry-run` previews the merge without saving.

For an unattended restore after reviewing the file:

```sh
kgear import setup.yaml --yes && kgear sync
```

The file carries saved version policies, krew selections and Helm repositories and plugins. It does not contain binaries, Kubernetes credentials, shell settings or cron entries. Tracking policies resolve against the destination machine; pin exact versions when you want the same releases. See [export and import](docs/reference.md#export-and-import) for details.

## Keeping tools current

```sh
kgear sync
```

Sync installs missing tools, updates tracking CLIs, and refreshes krew plugins, Helm repositories and Helm plugins. It never moves a pinned CLI or removes a tool. Tracking `latest` stays within the current major; choose a new major explicitly in the TUI.

To schedule sync at **11:10 on weekdays**:

```sh
kgear cron install
```

Review and confirm the crontab entry. `kgear cron remove` removes it again. Both commands leave unrelated entries alone.

Set `minAge: 3d` in the config to delay automatic CLI updates until a release is at least three days old. Manual installs still take the version you choose. See [minimum release age](docs/reference.md#minimum-release-age) for details and limitations.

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
minAge: 3d                        # optional; minimum release age for sync
clis:
  kubectl:  { pin: "1.34.2" }
  talosctl: { track: "1.11" }
  k9s:      { track: latest }
  helm:     { track: latest }
krew:
  # enabled: true                # optional; set up krew before choosing plugins
  plugins: [cnpg, neat, stern, tree, view-cert, virt, who-can]
helm:
  repos:
    jetstack: https://charts.jetstack.io
    cnpg:     https://cloudnative-pg.github.io/charts
  plugins:
    diff: https://github.com/databus23/helm-diff
```

See [minimum release age](docs/reference.md#minimum-release-age) for how `minAge` delays automatic CLI updates.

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

## Safety model

- **Checksums.** Every CLI download is verified against the sha256 its upstream project publishes before it is used; the installer and `self-update` check the release's `checksums.txt`.
- **No `sudo`.** Commands that need root, such as the ones `kgear takeover` prints, are only printed.
- **Where it writes.** Only to its own config, data, cache and state directories, the bin directory, and krew's and helm's own directories. It never overwrites a file in the bin directory that it does not own, and it edits the crontab only after you confirm.
- **Your cluster.** Read-only by construction: `kubectl version` and `talosctl version`, from the Health tab and `doctor` only.
- **Nothing happens behind your back.** The TUI applies tool changes only after you confirm, and `sync` never moves a pin or removes anything.

See [SECURITY.md](SECURITY.md) for how to report a vulnerability.

## Documentation

| Guide | What you will find |
|---|---|
| [TUI guide](docs/tui-guide.md) | Screens, version policies, status meanings, keyboard controls and themes |
| [Command reference](docs/reference.md) | Detailed command behavior, scheduled updates, diagnostics and maintenance |
| [Contributing](CONTRIBUTING.md) | Building, testing and adding a catalog tool |
| [Changelog](CHANGELOG.md) | Changes by release |
| [Security](SECURITY.md) | Reporting a vulnerability |

## Contributing

Issues and pull requests are welcome. To add a tool or work on kgear, start with [CONTRIBUTING.md](CONTRIBUTING.md).

## License

[MIT](LICENSE)
