#!/bin/sh
# dittybag installer. Usage:
#   curl -fsSL https://raw.githubusercontent.com/Andr0id88/dittybag/main/install.sh | sh
#
# Environment:
#   DITTYBAG_VERSION   release tag to install, e.g. v0.1.0 (default: latest)
#   DITTYBAG_BIN_DIR   install directory (default: $HOME/.local/bin)
#   DITTYBAG_BASE_URL  releases base URL (tests only; default is GitHub)
#
# With a file:// DITTYBAG_BASE_URL there is no redirect to follow, so
# DITTYBAG_VERSION is required there.
#
# Never uses sudo, never writes to /tmp, never edits shell rc files.
# The whole script lives in main(), called on the last line, so a download
# truncated over a pipe cannot execute a partial script.

REPO="Andr0id88/dittybag"
TMP_DIR=""
NEW_FILE=""

say() { printf '%s\n' "$*"; }
err() { printf 'dittybag install: %s\n' "$*" >&2; }
die() {
	err "$*"
	exit 1
}

cleanup() {
	if [ -n "$NEW_FILE" ]; then rm -f "$NEW_FILE"; fi
	if [ -n "$TMP_DIR" ]; then rm -rf "$TMP_DIR"; fi
}

have() { command -v "$1" >/dev/null 2>&1; }

# fetch <url> <dest file>
fetch() {
	if have curl; then
		curl -fsSL -o "$2" "$1"
	elif have wget; then
		wget -qO "$2" "$1"
	else
		die "need curl or wget"
	fi
}

detect_os() {
	os_name=$(uname -s)
	case "$os_name" in
	Linux) echo linux ;;
	Darwin) echo darwin ;;
	*) die "unsupported operating system: $os_name" ;;
	esac
}

detect_arch() {
	arch_name=$(uname -m)
	case "$arch_name" in
	x86_64 | amd64) echo amd64 ;;
	aarch64 | arm64) echo arm64 ;;
	*) die "unsupported architecture: $arch_name" ;;
	esac
}

# latest_tag <base url>: prints the latest release tag.
latest_tag() {
	if have curl; then
		final=$(curl -fsSLI -o /dev/null -w '%{url_effective}' "$1/latest") ||
			die "could not resolve the latest release from $1/latest"
		tag=${final##*/}
	elif have wget; then
		tag=$(wget -qO- "https://api.github.com/repos/$REPO/releases/latest" |
			sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | head -n 1)
	else
		die "need curl or wget"
	fi
	case "$tag" in
	v[0-9]*) echo "$tag" ;;
	*) die "could not resolve the latest release (got '$tag'); set DITTYBAG_VERSION" ;;
	esac
}

sha256_of() {
	if have sha256sum; then
		sha256sum "$1" | awk '{print $1}'
	elif have shasum; then
		shasum -a 256 "$1" | awk '{print $1}'
	else
		die "need sha256sum or shasum"
	fi
}

path_hint() {
	dir=$1
	case "$(basename "${SHELL:-}")" in
	zsh) line="echo 'export PATH=\"$dir:\$PATH\"' >> ~/.zshrc" ;;
	bash)
		# macOS terminals start login shells, which read ~/.bash_profile.
		rc=.bashrc
		if [ "$(uname -s)" = "Darwin" ]; then rc=.bash_profile; fi
		line="echo 'export PATH=\"$dir:\$PATH\"' >> ~/$rc"
		;;
	fish) line="fish_add_path '$dir'" ;;
	*) line="echo 'export PATH=\"$dir:\$PATH\"' >> ~/.profile" ;;
	esac
	say ""
	say "$dir is not on your PATH. Add it with:"
	say "  $line"
}

main() {
	trap cleanup EXIT
	trap 'exit 1' INT TERM HUP

	[ -n "${HOME:-}" ] || die "HOME is not set"
	have tar || die "need tar"

	base=${DITTYBAG_BASE_URL:-https://github.com/$REPO/releases}
	bin_dir=${DITTYBAG_BIN_DIR:-$HOME/.local/bin}
	target="$bin_dir/dittybag"

	os=$(detect_os) || exit 1
	arch=$(detect_arch) || exit 1

	tag=${DITTYBAG_VERSION:-}
	if [ -z "$tag" ]; then
		tag=$(latest_tag "$base") || exit 1
	fi
	case "$tag" in
	v[0-9]*) ;;
	*) die "invalid DITTYBAG_VERSION '$tag' (expected a tag like v0.1.0)" ;;
	esac
	asset="dittybag_${tag#v}_${os}_${arch}.tar.gz"
	url="$base/download/$tag"

	# Never clobber someone else's binary. Note: this probe executes the
	# existing file with the argument "version".
	if [ -e "$target" ]; then
		if ! existing=$("$target" version 2>&1); then
			die "$target exists but could not be run ($existing); remove it or fix permissions"
		fi
		case "$existing" in
		"dittybag "*) ;;
		*) die "$target exists and is not dittybag, refusing to overwrite it" ;;
		esac
	fi

	# Under $HOME, not /tmp: /tmp is often mounted noexec on hardened hosts.
	TMP_DIR=$(mktemp -d "$HOME/.dittybag-install.XXXXXX") ||
		die "could not create a temp directory under $HOME"

	say "Downloading dittybag $tag for $os/$arch"
	fetch "$url/$asset" "$TMP_DIR/$asset" || die "download failed: $url/$asset"
	fetch "$url/checksums.txt" "$TMP_DIR/checksums.txt" || die "download failed: $url/checksums.txt"

	want=$(awk -v f="$asset" '$2 == f || $2 == "*" f {print $1; exit}' "$TMP_DIR/checksums.txt")
	[ -n "$want" ] || die "no checksum for $asset in checksums.txt"
	got=$(sha256_of "$TMP_DIR/$asset") || exit 1
	if [ "$want" != "$got" ]; then
		die "checksum mismatch for $asset (expected $want, got $got), nothing installed"
	fi

	tar -xzf "$TMP_DIR/$asset" -C "$TMP_DIR" dittybag || die "could not extract $asset"

	mkdir -p "$bin_dir" || die "could not create $bin_dir"
	NEW_FILE="$bin_dir/.dittybag.new"
	rm -f "$NEW_FILE"
	cp "$TMP_DIR/dittybag" "$NEW_FILE" || die "could not write to $bin_dir"
	chmod 755 "$NEW_FILE" || die "could not chmod $NEW_FILE"

	# Exec-test before replacing anything: catches a wrong architecture or a
	# noexec bin dir while any existing dittybag is still untouched.
	if ! installed=$("$NEW_FILE" version 2>&1); then
		err "the downloaded binary does not run in $bin_dir:"
		err "$installed"
		exit 1
	fi
	mv -f "$NEW_FILE" "$target" || die "could not install to $target"
	NEW_FILE=""
	say "$installed"

	case ":${PATH:-}:" in
	*":$bin_dir:"*) ;;
	*) path_hint "$bin_dir" ;;
	esac

	say ""
	say "Run dittybag to start."
}

main "$@"
