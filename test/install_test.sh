#!/bin/sh
# Tests for install.sh. Plain POSIX sh; builds a fake release directory and
# serves it through file:// via KGEAR_BASE_URL. Run: sh test/install_test.sh
set -u

HERE=$(cd "$(dirname "$0")" && pwd)
INSTALLER="$HERE/../install.sh"
VERSION="v0.0.0-test"
FAILS=0
N=0

# Work under $HOME: /tmp may be noexec (the stub binary must be runnable).
WORK=$(mktemp -d "$HOME/.kgear-test.XXXXXX") || exit 1
trap 'rm -rf "$WORK"' EXIT

sha() {
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum "$1" | awk '{print $1}'
	else
		shasum -a 256 "$1" | awk '{print $1}'
	fi
}

# make_release <dir>: fake release for all four os/arch pairs.
make_release() {
	rel=$1
	dl="$rel/download/$VERSION"
	mkdir -p "$dl" "$WORK/stage"
	cat >"$WORK/stage/kgear" <<'STUB'
#!/bin/sh
if [ "${1:-}" = "version" ]; then
	echo "kgear v0.0.0-test (test, test)"
fi
STUB
	chmod 755 "$WORK/stage/kgear"
	echo readme >"$WORK/stage/README.md"
	echo license >"$WORK/stage/LICENSE"
	: >"$dl/checksums.txt"
	for os in linux darwin; do
		for arch in amd64 arm64; do
			name="kgear_${VERSION#v}_${os}_${arch}.tar.gz"
			tar -czf "$dl/$name" -C "$WORK/stage" kgear README.md LICENSE
			printf '%s  %s\n' "$(sha "$dl/$name")" "$name" >>"$dl/checksums.txt"
		done
	done
}

# run_installer: runs install.sh with a clean env; sets OUT and RC.
# Callers set BIN, REL, HOMEDIR and optionally EXTRA_PATH/TMPDIR_OVERRIDE.
run_installer() {
	OUT=$(HOME="$HOMEDIR" \
		PATH="${PATH_OVERRIDE:-${EXTRA_PATH:+$EXTRA_PATH:}$PATH}" \
		TMPDIR="${TMPDIR_OVERRIDE:-${TMPDIR:-/tmp}}" \
		KGEAR_VERSION="$VERSION" \
		KGEAR_BIN_DIR="$BIN" \
		KGEAR_BASE_URL="file://$REL" \
		SHELL="${SHELL_OVERRIDE:-/bin/sh}" \
		"$SH" "$INSTALLER" 2>&1)
	RC=$?
}

fresh() {
	N=$((N + 1))
	CASE="$WORK/case$N"
	HOMEDIR="$CASE/home"
	BIN="$CASE/bin"
	mkdir -p "$HOMEDIR"
	REL="$WORK/rel"
	EXTRA_PATH=""
	TMPDIR_OVERRIDE=""
	SHELL_OVERRIDE=""
	PATH_OVERRIDE=""
}

ok() { echo "ok   - $1"; }
bad() {
	echo "FAIL - $1"
	echo "$OUT" | sed 's/^/       | /'
	FAILS=$((FAILS + 1))
}

make_release "$WORK/rel"

SH=$(command -v sh)

# uname_stub <os> <arch>: a uname reporting this platform in $CASE/stubs.
uname_stub() {
	mkdir -p "$CASE/stubs"
	cat >"$CASE/stubs/uname" <<STUB
#!/bin/sh
case "\${1:-}" in
-s) echo $1 ;;
*) echo $2 ;;
esac
STUB
	chmod 755 "$CASE/stubs/uname"
}

# darwin_toolbox: PATH_OVERRIDE holding only what install.sh needs, with a
# Darwin/arm64 uname and shasum instead of sha256sum, like a macOS runner.
# Uses the real shasum when present, else a stub printing its format.
darwin_toolbox() {
	uname_stub Darwin arm64
	tb="$CASE/toolbox"
	mkdir -p "$tb"
	for c in curl tar gzip awk mktemp basename rm mkdir cp chmod mv sed head cat; do
		p=$(command -v "$c") || continue
		ln -s "$p" "$tb/$c"
	done
	if real=$(command -v shasum); then
		ln -s "$real" "$tb/shasum"
	else
		cat >"$tb/shasum" <<STUB
#!/bin/sh
[ "\$1" = "-a" ] && [ "\$2" = 256 ] || exit 2
exec $(command -v sha256sum) "\$3"
STUB
		chmod 755 "$tb/shasum"
	fi
	PATH_OVERRIDE="$CASE/stubs:$tb"
}

# 1. installs into the bin dir
fresh
run_installer
if [ "$RC" -eq 0 ] && [ -x "$BIN/kgear" ] && echo "$OUT" | grep -q 'kgear v0.0.0-test' &&
	echo "$OUT" | grep -q 'Run kgear to start.'; then
	ok "installs into KGEAR_BIN_DIR"
else bad "installs into KGEAR_BIN_DIR (rc=$RC)"; fi

# 2. only the binary lands in the bin dir, no leftovers
if [ "$(find "$BIN" -mindepth 1 | wc -l | tr -d ' ')" = "1" ]; then ok "bin dir holds only kgear"; else
	OUT=$(find "$BIN")
	bad "bin dir holds only kgear"
fi

# 3. bad checksum: exit 1, nothing installed
fresh
BADREL="$WORK/badrel"
make_release "$BADREL"
sed 's/^[0-9a-f]\{8\}/00000000/' "$BADREL/download/$VERSION/checksums.txt" >"$BADREL/c.txt"
cat "$BADREL/c.txt" >"$BADREL/download/$VERSION/checksums.txt"
REL="$BADREL"
run_installer
if [ "$RC" -eq 1 ] && [ ! -e "$BIN/kgear" ] && echo "$OUT" | grep -qi 'checksum'; then
	ok "checksum mismatch aborts, nothing installed"
else bad "checksum mismatch aborts, nothing installed (rc=$RC)"; fi

# 4. TMPDIR=/nonexistent still works
fresh
TMPDIR_OVERRIDE=/nonexistent
run_installer
if [ "$RC" -eq 0 ] && [ -x "$BIN/kgear" ]; then ok "works with TMPDIR=/nonexistent"; else
	bad "works with TMPDIR=/nonexistent (rc=$RC)"
fi

# 5. unknown arch
fresh
mkdir -p "$CASE/stubs"
cat >"$CASE/stubs/uname" <<'STUB'
#!/bin/sh
case "${1:-}" in
-s) echo Linux ;;
*) echo mips ;;
esac
STUB
chmod 755 "$CASE/stubs/uname"
EXTRA_PATH="$CASE/stubs"
run_installer
if [ "$RC" -eq 1 ] && echo "$OUT" | grep -q 'unsupported architecture: mips' && [ ! -e "$BIN/kgear" ]; then
	ok "unsupported architecture"
else bad "unsupported architecture (rc=$RC)"; fi

# 6. unknown os
fresh
mkdir -p "$CASE/stubs"
cat >"$CASE/stubs/uname" <<'STUB'
#!/bin/sh
case "${1:-}" in
-s) echo FreeBSD ;;
*) echo x86_64 ;;
esac
STUB
chmod 755 "$CASE/stubs/uname"
EXTRA_PATH="$CASE/stubs"
run_installer
if [ "$RC" -eq 1 ] && echo "$OUT" | grep -q 'unsupported operating system: FreeBSD'; then
	ok "unsupported operating system"
else bad "unsupported operating system (rc=$RC)"; fi

# 7. PATH hints per shell, on Linux (bash differs on Darwin, see 17)
for pair in "/bin/zsh:~/.zshrc" "/bin/bash:~/.bashrc" "/usr/bin/fish:fish_add_path" "/bin/dash:~/.profile"; do
	fresh
	uname_stub Linux x86_64
	EXTRA_PATH="$CASE/stubs"
	SHELL_OVERRIDE=${pair%%:*}
	want=${pair#*:}
	run_installer
	if [ "$RC" -eq 0 ] && echo "$OUT" | grep -q "$want" && echo "$OUT" | grep -qF "$BIN"; then
		ok "PATH hint for $SHELL_OVERRIDE"
	else bad "PATH hint for $SHELL_OVERRIDE (rc=$RC)"; fi
done

# 8. exact zsh line
fresh
SHELL_OVERRIDE=/bin/zsh
run_installer
if echo "$OUT" | grep -qF "echo 'export PATH=\"$BIN:\$PATH\"' >> ~/.zshrc"; then ok "zsh hint is the exact line"; else
	bad "zsh hint is the exact line"
fi

# 9. no hint when bin dir is on PATH
fresh
EXTRA_PATH="$BIN"
run_installer
if [ "$RC" -eq 0 ] && ! echo "$OUT" | grep -qi 'not on your PATH'; then ok "no PATH hint when on PATH"; else
	bad "no PATH hint when on PATH"
fi

# 10. temp dir removed, on success and on failure
fresh
run_installer
left=$(find "$HOMEDIR" -maxdepth 1 -name '.kgear-install.*' | wc -l)
if [ "$left" -eq 0 ]; then ok "temp dir removed after success"; else
	OUT="left=$left"
	bad "temp dir removed after success"
fi
fresh
REL="$BADREL"
run_installer
left=$(find "$HOMEDIR" -maxdepth 1 -name '.kgear-install.*' | wc -l)
if [ "$left" -eq 0 ]; then ok "temp dir removed after failure"; else
	OUT="left=$left"
	bad "temp dir removed after failure"
fi

# 11. refuses to clobber someone else's binary
fresh
mkdir -p "$BIN"
printf '#!/bin/sh\necho other-tool 1.0\n' >"$BIN/kgear"
chmod 755 "$BIN/kgear"
run_installer
if [ "$RC" -eq 1 ] && grep -q other-tool "$BIN/kgear" && echo "$OUT" | grep -q -e 'not kgear' -e refusing; then
	ok "refuses to overwrite a non-kgear file"
else bad "refuses to overwrite a non-kgear file (rc=$RC)"; fi

# 12. replaces an existing kgear
fresh
mkdir -p "$BIN"
printf '#!/bin/sh\necho "kgear v0.0.0-old (x, y)"\n' >"$BIN/kgear"
chmod 755 "$BIN/kgear"
run_installer
if [ "$RC" -eq 0 ] && "$BIN/kgear" version | grep -q 'v0.0.0-test'; then ok "replaces an existing kgear"; else
	bad "replaces an existing kgear (rc=$RC)"
fi

# 13. missing asset fails cleanly
fresh
REL="$WORK/empty"
mkdir -p "$REL"
run_installer
if [ "$RC" -eq 1 ] && [ ! -e "$BIN/kgear" ]; then ok "download failure exits 1"; else
	bad "download failure exits 1 (rc=$RC)"
fi

# 14. latest resolved through a stubbed curl redirect
REAL_CURL=$(command -v curl)
# make_curl_stub <url_effective to print> [release list body file]: the
# list request (KGEAR_API_URL/releases?per_page=1) prints the file, or
# fails like curl -f on a 404 when there is none.
make_curl_stub() {
	mkdir -p "$CASE/stubs"
	cat >"$CASE/stubs/curl" <<STUB
#!/bin/sh
for a in "\$@"; do
	if [ "\$a" = "-fsSLI" ]; then echo "$1"; exit 0; fi
	case "\$a" in
	*'/releases?per_page=1')
		if [ -n "${2:-}" ]; then cat "${2:-}"; exit 0; fi
		exit 22
		;;
	esac
done
exec "$REAL_CURL" "\$@"
STUB
	chmod 755 "$CASE/stubs/curl"
	EXTRA_PATH="$CASE/stubs"
}
# Release lists as the API prints them: pretty JSON, newest first.
cat >"$WORK/list-pre.json" <<JSON
[
  {
	"url": "https://api.example.invalid/repos/o/r/releases/2",
	"html_url": "https://example.invalid/releases/tag/$VERSION",
	"tag_name": "$VERSION",
	"name": "$VERSION",
	"prerelease": true,
	"assets": [
	  {
		"name": "checksums.txt"
	  }
	]
  }
]
JSON
printf '[\n\n]\n' >"$WORK/list-empty.json"
fresh
make_curl_stub "https://example.invalid/releases/tag/$VERSION"
run_installer_nover() {
	OUT=$(HOME="$HOMEDIR" PATH="${PATH_OVERRIDE:-$EXTRA_PATH:$PATH}" KGEAR_BIN_DIR="$BIN" \
		KGEAR_BASE_URL="file://$REL" KGEAR_API_URL="https://api.example.invalid/repos/o/r" \
		SHELL=/bin/sh "$SH" "$INSTALLER" 2>&1)
	RC=$?
}
run_installer_nover
if [ "$RC" -eq 0 ] && [ -x "$BIN/kgear" ] && ! echo "$OUT" | grep -q 'prerelease'; then
	ok "latest tag taken from redirect"
else
	bad "latest tag taken from redirect (rc=$RC)"
fi
fresh
make_curl_stub "https://example.invalid/releases/latest"
run_installer_nover
if [ "$RC" -eq 1 ] && [ ! -e "$BIN/kgear" ]; then ok "garbage latest url is an error"; else
	bad "garbage latest url is an error (rc=$RC)"
fi

# 14b. no stable release (latest redirects to the release list): the newest
# prerelease is installed, with a notice
fresh
make_curl_stub "https://example.invalid/releases" "$WORK/list-pre.json"
run_installer_nover
if [ "$RC" -eq 0 ] && [ -x "$BIN/kgear" ] &&
	echo "$OUT" | grep -qxF "No stable release yet; installing prerelease $VERSION."; then
	ok "no stable release: installs the newest prerelease"
else bad "no stable release: installs the newest prerelease (rc=$RC)"; fi

# 14c. no release at all, or the list cannot be read: a clear error
for body in "$WORK/list-empty.json" ""; do
	fresh
	make_curl_stub "https://example.invalid/releases" "$body"
	run_installer_nover
	what="list fails"
	if [ -n "$body" ]; then what="empty list"; fi
	if [ "$RC" -eq 1 ] && [ ! -e "$BIN/kgear" ] &&
		echo "$OUT" | grep -qF 'could not find a release; set KGEAR_VERSION=<tag> (see https://github.com/Andr0id88/kgear/releases)'; then
		ok "no release ($what): clear error"
	else bad "no release ($what): clear error (rc=$RC)"; fi
done

# 14d. the latest lookup itself fails: the same clear error
fresh
mkdir -p "$CASE/stubs"
printf '#!/bin/sh\nexit 6\n' >"$CASE/stubs/curl"
chmod 755 "$CASE/stubs/curl"
EXTRA_PATH="$CASE/stubs"
run_installer_nover
if [ "$RC" -eq 1 ] && echo "$OUT" | grep -qF 'set KGEAR_VERSION=<tag> (see https://github.com/Andr0id88/kgear/releases)'; then
	ok "failed latest lookup: clear error"
else bad "failed latest lookup: clear error (rc=$RC)"; fi

# 14e. without curl, wget asks the API: a stable release is taken as is,
# else the newest prerelease, else the clear error
REAL_SH=$(command -v sh)
wget_toolbox() { # <latest body file or ""> <list body file or "">
	tb="$CASE/toolbox"
	mkdir -p "$tb"
	for c in tar gzip awk mktemp basename rm mkdir cp chmod mv sed head cat uname sha256sum shasum; do
		p=$(command -v "$c") || continue
		ln -s "$p" "$tb/$c"
	done
	cat >"$tb/wget" <<STUB
#!$REAL_SH
# wget -qO <dest> <url> | wget -qO- <url>
dest=-
case "\$1" in -qO-) url=\$2 ;; -qO) dest=\$2; url=\$3 ;; *) exit 2 ;; esac
case "\$url" in
*/releases/latest) src="$1" ;;
*'/releases?per_page=1') src="$2" ;;
file://*) src=\${url#file://} ;;
*) exit 4 ;;
esac
[ -n "\$src" ] && [ -f "\$src" ] || exit 8
if [ "\$dest" = - ]; then cat "\$src"; else cat "\$src" >"\$dest"; fi
STUB
	chmod 755 "$tb/wget"
	PATH_OVERRIDE="$tb"
}
printf '{\n  "tag_name": "%s",\n  "prerelease": false\n}\n' "$VERSION" >"$WORK/latest-stable.json"
fresh
wget_toolbox "$WORK/latest-stable.json" ""
run_installer_nover
if [ "$RC" -eq 0 ] && [ -x "$BIN/kgear" ] && ! echo "$OUT" | grep -q prerelease; then
	ok "wget: stable release installed"
else bad "wget: stable release installed (rc=$RC)"; fi
fresh
wget_toolbox "" "$WORK/list-pre.json"
run_installer_nover
if [ "$RC" -eq 0 ] && [ -x "$BIN/kgear" ] &&
	echo "$OUT" | grep -qxF "No stable release yet; installing prerelease $VERSION."; then
	ok "wget: no stable release installs the newest prerelease"
else bad "wget: no stable release installs the newest prerelease (rc=$RC)"; fi
fresh
wget_toolbox "" "$WORK/list-empty.json"
run_installer_nover
if [ "$RC" -eq 1 ] && [ ! -e "$BIN/kgear" ] && echo "$OUT" | grep -qF 'could not find a release; set KGEAR_VERSION=<tag>'; then
	ok "wget: no release is a clear error"
else bad "wget: no release is a clear error (rc=$RC)"; fi
PATH_OVERRIDE=""

# 15. invalid KGEAR_VERSION
fresh
OUT=$(HOME="$HOMEDIR" KGEAR_VERSION=banana KGEAR_BIN_DIR="$BIN" KGEAR_BASE_URL="file://$REL" sh "$INSTALLER" 2>&1)
RC=$?
if [ "$RC" -eq 1 ] && echo "$OUT" | grep -q 'invalid KGEAR_VERSION'; then ok "invalid KGEAR_VERSION rejected"; else
	bad "invalid KGEAR_VERSION rejected (rc=$RC)"
fi

# 16. checksums.txt without the asset line, and with only a prefix-sharing name,
# on the host and on a simulated macOS (Darwin/arm64, shasum only)
for plat in host darwin; do for mode in missing prefix; do
	fresh
	if [ "$plat" = darwin ]; then darwin_toolbox; fi
	R="$WORK/rel-$plat-$mode"
	make_release "$R"
	c="$R/download/$VERSION/checksums.txt"
	# Drop every archive line, whatever platform runs this (macOS CI is arm64).
	grep -v '\.tar\.gz$' "$c" >"$c.new"
	if [ "$mode" = prefix ]; then
		for n in "$R/download/$VERSION"/*.tar.gz; do
			printf '%s  %s.sbom\n' "$(sha "$n")" "$(basename "$n")" >>"$c.new"
		done
	fi
	cat "$c.new" >"$c"
	REL="$R"
	run_installer
	if [ "$RC" -eq 1 ] && [ ! -e "$BIN/kgear" ] && echo "$OUT" | grep -q 'no checksum'; then
		ok "checksums.txt $mode ($plat): aborts"
	else bad "checksums.txt $mode ($plat): aborts (rc=$RC)"; fi
done; done

# 16b. the shasum branch (simulated macOS) accepts a good sum, rejects a bad one
fresh
darwin_toolbox
run_installer
if [ "$RC" -eq 0 ] && [ -x "$BIN/kgear" ] && echo "$OUT" | grep -q 'darwin/arm64'; then
	ok "darwin shasum: good checksum installs"
else bad "darwin shasum: good checksum installs (rc=$RC)"; fi
fresh
darwin_toolbox
REL="$BADREL"
run_installer
if [ "$RC" -eq 1 ] && [ ! -e "$BIN/kgear" ] && echo "$OUT" | grep -q 'checksum mismatch'; then
	ok "darwin shasum: mismatch aborts"
else bad "darwin shasum: mismatch aborts (rc=$RC)"; fi

# 17. darwin + bash hints at ~/.bash_profile; fish dir is quoted
fresh
uname_stub Darwin x86_64
EXTRA_PATH="$CASE/stubs"
SHELL_OVERRIDE=/bin/bash
run_installer
if [ "$RC" -eq 0 ] && echo "$OUT" | grep -qF "echo 'export PATH=\"$BIN:\$PATH\"' >> ~/.bash_profile"; then
	ok "darwin bash hint uses .bash_profile"
else
	bad "darwin bash hint uses .bash_profile (rc=$RC)"
fi
fresh
SHELL_OVERRIDE=/usr/bin/fish
run_installer
if echo "$OUT" | grep -qF "fish_add_path '$BIN'"; then ok "fish hint quotes the dir"; else bad "fish hint quotes the dir"; fi

# 18. binary that does not run: old kgear untouched
fresh
mkdir -p "$BIN"
printf '#!/bin/sh\necho "kgear v0.0.0-old (x, y)"\n' >"$BIN/kgear"
chmod 755 "$BIN/kgear"
BADBIN="$WORK/badbin"
make_release "$BADBIN"
printf '#!/bin/sh\nexit 3\n' >"$WORK/stage/kgear"
d="$BADBIN/download/$VERSION"
for os in linux darwin; do for arch in amd64 arm64; do
	n="kgear_${VERSION#v}_${os}_${arch}.tar.gz"
	tar -czf "$d/$n" -C "$WORK/stage" kgear
done; done
: >"$d/checksums.txt"
for f in "$d"/*.tar.gz; do printf '%s  %s\n' "$(sha "$f")" "$(basename "$f")" >>"$d/checksums.txt"; done
REL="$BADBIN"
run_installer
if [ "$RC" -eq 1 ] && "$BIN/kgear" version | grep -q 'v0.0.0-old' && [ ! -e "$BIN/.kgear.new" ]; then
	ok "failing new binary leaves old one untouched"
else bad "failing new binary leaves old one untouched (rc=$RC)"; fi

# 19. existing non-runnable file is reported as such
fresh
mkdir -p "$BIN"
echo data >"$BIN/kgear"
chmod 644 "$BIN/kgear"
run_installer
if [ "$RC" -eq 1 ] && echo "$OUT" | grep -q 'could not be run'; then ok "non-runnable existing file reported"; else
	bad "non-runnable existing file reported (rc=$RC)"
fi

echo
if [ "$FAILS" -eq 0 ]; then echo "all passed"; else
	echo "$FAILS failed"
	exit 1
fi
