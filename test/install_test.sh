#!/bin/sh
# Tests for install.sh. Plain POSIX sh; builds a fake release directory and
# serves it through file:// via DITTYBAG_BASE_URL. Run: sh test/install_test.sh
set -u

HERE=$(cd "$(dirname "$0")" && pwd)
INSTALLER="$HERE/../install.sh"
VERSION="v0.0.0-test"
FAILS=0
N=0

# Work under $HOME: /tmp may be noexec (the stub binary must be runnable).
WORK=$(mktemp -d "$HOME/.dittybag-test.XXXXXX") || exit 1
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
	cat >"$WORK/stage/dittybag" <<'STUB'
#!/bin/sh
if [ "${1:-}" = "version" ]; then
	echo "dittybag v0.0.0-test (test, test)"
fi
STUB
	chmod 755 "$WORK/stage/dittybag"
	echo readme >"$WORK/stage/README.md"
	echo license >"$WORK/stage/LICENSE"
	: >"$dl/checksums.txt"
	for os in linux darwin; do
		for arch in amd64 arm64; do
			name="dittybag_${VERSION#v}_${os}_${arch}.tar.gz"
			tar -czf "$dl/$name" -C "$WORK/stage" dittybag README.md LICENSE
			printf '%s  %s\n' "$(sha "$dl/$name")" "$name" >>"$dl/checksums.txt"
		done
	done
}

# run_installer: runs install.sh with a clean env; sets OUT and RC.
# Callers set BIN, REL, HOMEDIR and optionally EXTRA_PATH/TMPDIR_OVERRIDE.
run_installer() {
	OUT=$(HOME="$HOMEDIR" \
		PATH="${EXTRA_PATH:+$EXTRA_PATH:}$PATH" \
		TMPDIR="${TMPDIR_OVERRIDE:-${TMPDIR:-/tmp}}" \
		DITTYBAG_VERSION="$VERSION" \
		DITTYBAG_BIN_DIR="$BIN" \
		DITTYBAG_BASE_URL="file://$REL" \
		SHELL="${SHELL_OVERRIDE:-/bin/sh}" \
		sh "$INSTALLER" 2>&1)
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
}

ok() { echo "ok   - $1"; }
bad() {
	echo "FAIL - $1"
	echo "$OUT" | sed 's/^/       | /'
	FAILS=$((FAILS + 1))
}

make_release "$WORK/rel"

# 1. installs into the bin dir
fresh
run_installer
if [ "$RC" -eq 0 ] && [ -x "$BIN/dittybag" ] && echo "$OUT" | grep -q 'dittybag v0.0.0-test' &&
	echo "$OUT" | grep -q 'Run dittybag to start.'; then
	ok "installs into DITTYBAG_BIN_DIR"
else bad "installs into DITTYBAG_BIN_DIR (rc=$RC)"; fi

# 2. only the binary lands in the bin dir, no leftovers
if [ "$(find "$BIN" -mindepth 1 | wc -l | tr -d ' ')" = "1" ]; then ok "bin dir holds only dittybag"; else
	OUT=$(find "$BIN")
	bad "bin dir holds only dittybag"
fi

# 3. bad checksum: exit 1, nothing installed
fresh
BADREL="$WORK/badrel"
make_release "$BADREL"
sed 's/^[0-9a-f]\{8\}/00000000/' "$BADREL/download/$VERSION/checksums.txt" >"$BADREL/c.txt"
cat "$BADREL/c.txt" >"$BADREL/download/$VERSION/checksums.txt"
REL="$BADREL"
run_installer
if [ "$RC" -eq 1 ] && [ ! -e "$BIN/dittybag" ] && echo "$OUT" | grep -qi 'checksum'; then
	ok "checksum mismatch aborts, nothing installed"
else bad "checksum mismatch aborts, nothing installed (rc=$RC)"; fi

# 4. TMPDIR=/nonexistent still works
fresh
TMPDIR_OVERRIDE=/nonexistent
run_installer
if [ "$RC" -eq 0 ] && [ -x "$BIN/dittybag" ]; then ok "works with TMPDIR=/nonexistent"; else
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
if [ "$RC" -eq 1 ] && echo "$OUT" | grep -q 'unsupported architecture: mips' && [ ! -e "$BIN/dittybag" ]; then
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

# 7. PATH hints per shell
for pair in "/bin/zsh:~/.zshrc" "/bin/bash:~/.bashrc" "/usr/bin/fish:fish_add_path" "/bin/dash:~/.profile"; do
	fresh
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
left=$(find "$HOMEDIR" -maxdepth 1 -name '.dittybag-install.*' | wc -l)
if [ "$left" -eq 0 ]; then ok "temp dir removed after success"; else
	OUT="left=$left"
	bad "temp dir removed after success"
fi
fresh
REL="$BADREL"
run_installer
left=$(find "$HOMEDIR" -maxdepth 1 -name '.dittybag-install.*' | wc -l)
if [ "$left" -eq 0 ]; then ok "temp dir removed after failure"; else
	OUT="left=$left"
	bad "temp dir removed after failure"
fi

# 11. refuses to clobber someone else's binary
fresh
mkdir -p "$BIN"
printf '#!/bin/sh\necho other-tool 1.0\n' >"$BIN/dittybag"
chmod 755 "$BIN/dittybag"
run_installer
if [ "$RC" -eq 1 ] && grep -q other-tool "$BIN/dittybag" && echo "$OUT" | grep -qi 'not dittybag\|refusing'; then
	ok "refuses to overwrite a non-dittybag file"
else bad "refuses to overwrite a non-dittybag file (rc=$RC)"; fi

# 12. replaces an existing dittybag
fresh
mkdir -p "$BIN"
printf '#!/bin/sh\necho "dittybag v0.0.0-old (x, y)"\n' >"$BIN/dittybag"
chmod 755 "$BIN/dittybag"
run_installer
if [ "$RC" -eq 0 ] && "$BIN/dittybag" version | grep -q 'v0.0.0-test'; then ok "replaces an existing dittybag"; else
	bad "replaces an existing dittybag (rc=$RC)"
fi

# 13. missing asset fails cleanly
fresh
REL="$WORK/empty"
mkdir -p "$REL"
run_installer
if [ "$RC" -eq 1 ] && [ ! -e "$BIN/dittybag" ]; then ok "download failure exits 1"; else
	bad "download failure exits 1 (rc=$RC)"
fi

echo
if [ "$FAILS" -eq 0 ]; then echo "all passed"; else
	echo "$FAILS failed"
	exit 1
fi
