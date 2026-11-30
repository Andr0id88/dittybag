# Security policy

## Supported versions

Only the latest release receives security fixes. Please update with `kgear self-update` before reporting.

## Reporting a vulnerability

Please do not open a public issue for a security problem. Use GitHub's private vulnerability reporting instead: open the repository's **Security** tab and choose **Report a vulnerability**. Include what you found, how to reproduce it and which version you tested (`kgear version`).

You can expect an acknowledgement within a few days. Fixes land in a new release, and you will be credited if you want to be.

## Security model

- **Checksums.** Every CLI download is verified against the sha256 published by the upstream project before the binary is used. A mismatch aborts the install. The same applies to `kgear self-update` and the installer, which check the release's `checksums.txt`.
- **Plugins.** Krew plugins and helm plugins rely on krew's and helm's own verification. kgear does not add to it.
- **No privilege escalation.** kgear never runs `sudo`. Commands that need root, such as the ones `kgear takeover` prints, are only printed.
- **Where it writes.** Only under the home directory and the configured bin dir. A file in the bin dir that kgear does not own is never overwritten.
- **Cluster access.** Limited to `kubectl version` and `talosctl version`, to detect version skew. kgear never changes a cluster.

## Out of scope

- A compromise of an upstream release together with its published checksum file. kgear trusts the upstream project's checksums, so it cannot detect that.
- Problems in the tools kgear installs. Report those to their own projects.
- Anything that needs an attacker who already controls your user account or your shell startup files.
