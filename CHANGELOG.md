# Changelog

All notable changes to kgear are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and kgear uses
[Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [0.1.0-rc3] - 2026-11-30

### Added

- Portable setup files with `kgear export` and a reviewed, additive `kgear import` (`--dry-run`, `--yes`).
- Krew setup from an empty plugin tab, with explicit review and automatic index refresh.
- A handover step after apply, commands-only copying and a recheck action.

- A TUI with Home, CLIs, Krew plugins, Helm repos, Helm plugins and Health tabs, a details pane that follows the cursor, a review screen before anything changes, and three colour themes: `kgear`, `terminal` and `mono` (`--theme`, `KGEAR_THEME`, `T` in the TUI; `NO_COLOR` is honoured).
- CLI versions side by side, each callable by name (`talosctl-1-11-3`), with three policies per tool: pin an exact version, track a minor line, or track the latest release without crossing a major.
- Parallel, checksum-verified downloads with a live progress bar per tool and clean cancellation.
- `kgear sync`, a headless update for cron: installs what is missing, moves tracked tools forward, upgrades krew plugins, refreshes helm repos and updates helm plugins. It never moves a pinned tool and never removes anything.
- `kgear doctor`, a read-only health check for PATH, shadowed binaries, completions, cron, the last sync and version skew against the current cluster.
- `kgear cleanup` to remove old CLI versions, `kgear takeover` to print the commands that retire system copies, `kgear cron install` and `kgear cron remove` to manage the crontab line, and `kgear self-update`.
- Quick commands that skip the TUI: `kgear use`, `install`, `remove`, `list` and `outdated`.
- The version picker and the details pane say each release's channel (stable, alpha, beta, rc) and age, and mark the latest stable release and the newest of each minor line.
- An optional minimum release age for `kgear sync` (`minAge: 3d` in the config, off by default): cron waits until a new CLI release is that old before installing it.
- A first run that finds what is already on the machine and ticks it.
- A one-line installer that verifies the release checksum, and prebuilt binaries for Linux and macOS on amd64 and arm64.

### Fixed

- Newly selected kubectl and Helm dependencies are recognized before observation refreshes.
- Helm repository creation is explicit in the empty state and key bar.
- Configuration loading rejects extra YAML documents instead of silently ignoring them.

### Security

- Every CLI download is checked against the sha256 published by its upstream project before it is used.
- kgear never runs `sudo`. It writes only to its own config, data, cache and state directories, the bin directory, and krew's and helm's own directories; it edits the crontab only after you confirm.
- Cluster access is limited to `kubectl version` and `talosctl version`.

kgear was developed under the name dittybag before its first release.
