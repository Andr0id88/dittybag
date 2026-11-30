# Contributing to kgear

Thanks for wanting to help. Bug reports, catalog additions and small fixes are all welcome. For anything bigger, please open an issue first so we can agree on the direction.

## Prerequisites

- Go 1.27.4 or newer (the version in `go.mod`).
- `golangci-lint` v2.15.0 to run the linter locally.
- `shellcheck` if you touch `install.sh` or `test/install_test.sh`.

## Build and run from source

```sh
git clone https://github.com/Andr0id88/kgear
cd kgear
go build -o kgear .
./kgear version
```

kgear reads and writes your real config, bin dir, krew and helm setup. When you try a change, point `HOME` at a throwaway directory so kgear's config, installs and caches land there instead of in your own:

```sh
SMOKE=$(mktemp -d "$HOME/.kgear-smoke.XXXX")
env -u KUBECONFIG -u TALOSCONFIG -u KREW_ROOT \
    -u XDG_CONFIG_HOME -u XDG_CACHE_HOME -u XDG_DATA_HOME -u XDG_STATE_HOME \
    HOME="$SMOKE" ./kgear doctor
rm -rf "$SMOKE"
```

A throwaway `HOME` does not isolate everything:

- The crontab belongs to your user, not to `HOME`. Never run `kgear cron install`, or use the cron row on the Health tab, from a smoke `HOME`: it would add a line to your real crontab.
- `KUBECONFIG` and `TALOSCONFIG` from your environment still point `kgear doctor` and the Health tab at your real cluster. Those checks are read-only; the `env -u` above avoids any contact.
- `KREW_ROOT`, the `XDG_*` directories and helm's `HELM_*` directories, when set, take precedence over `HOME`. Unset them too.

## Checks before you open a pull request

CI runs these; please run them locally first.

```sh
go test -race ./...
go vet ./...
golangci-lint run          # golangci-lint v2.15.0
sh test/install_test.sh
go generate ./... && git diff --exit-code README.md
```

`go generate` rewrites the tools table in `README.md` from the catalog. If the diff is not empty, commit the regenerated file.

## Adding a tool to the catalog

Tools live in `internal/catalog/catalog.yaml`. An entry looks like this:

```yaml
- name: stern
  description: Multi-pod log tailing for Kubernetes
  homepage: https://github.com/stern/stern
  repo: stern/stern
  asset: stern_{{.Version}}_{{.OS}}_{{.Arch}}.tar.gz
  archive: tar.gz
  binPath: stern
  checksum:
    file: checksums.txt
  versionArgs: [--version]
```

The fields:

- `name`, `description`, `homepage`, `repo` (the GitHub `owner/name` that publishes releases).
- `asset`: the download file name, as a template. Variables: `{{.Version}}` (no `v`), `{{.Tag}}`, `{{.OS}}`, `{{.Arch}}`, `{{.Repo}}`.
- `url`: only when the download is not a GitHub release asset. The default is the release download URL of `repo`.
- `archive`: `tar.gz`, or `none` for a bare binary. `binPath` is the binary's path inside the archive.
- `binaries`: only when one release ships several binaries.
- `osMap` and `archMap`: rename `linux`, `darwin`, `amd64` or `arm64` where the project uses other words.
- `tagPrefix`: for monorepos whose tags carry a prefix.
- `unsupported`: targets with no upstream build, such as `[darwin/amd64]`.
- `versionArgs`: the arguments that print the installed version.
- `checksum`: exactly one of `file` (a sums file in the same release) or `url` (a per-asset sum URL), plus `format: bsd` for BSD-style sums.

Two rules apply to every entry:

1. **It needs a checksum source from the upstream project.** kgear refuses to use a binary it cannot verify, so a tool without published sha256 sums cannot be added. `TestEveryToolHasOneChecksumSource` enforces exactly one source.
2. **It must render for all four targets** (linux and darwin, amd64 and arm64), or list the ones it does not support under `unsupported`. `TestEveryToolRendersAllTargets` fails on empty or unrendered fields.

Run `go test ./internal/catalog/` and then `go generate ./...` to refresh the README table.

## Commit messages

Use [Conventional Commits](https://www.conventionalcommits.org/): `feat(tui): ...`, `fix(sync): ...`, `docs: ...`, `test: ...`, `refactor: ...`. Keep the subject short and in the imperative. Explain the why in the body when it is not obvious.

Please do not add generated-by or co-author trailers for tools.

## Recording the demo GIF

The demo in the README is recorded with VHS from `docs/demo.tape`. The comment at the top of that file lists the exact commands, including the throwaway `HOME` that keeps your machine out of the recording.

## Safety rules that changes must keep

kgear is trusted to run on workstations, so these are not negotiable:

- No `sudo`, ever. Commands that need root are printed for the user to run, never run by kgear.
- Cluster access is read-only and limited to `kubectl version` and `talosctl version`.
- `kgear sync` never removes anything and never moves a pinned tool.
- Removal always asks first and lists exactly what goes.
- A download is verified against its upstream checksum before it is used.
- kgear never overwrites a file in the bin dir that it does not own.
