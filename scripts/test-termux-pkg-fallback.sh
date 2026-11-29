#!/data/data/com.termux/files/usr/bin/bash
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT
mkdir -p "$TMP/bin"
cat > "$TMP/bin/pkg" <<'PKG'
#!/usr/bin/env bash
set -euo pipefail
args=("$@")
[[ "${#args[@]}" -eq 3 ]]
printf '<%s>\n' "${args[@]}"
PKG
chmod 700 "$TMP/bin/pkg"
PATH="$TMP/bin:$PATH"
export PATH
source "$ROOT/scripts/termux-pkg.sh"
TERMUX_PKG_BIN="$TMP/bin/pkg"
TERMUX_BASH_BIN="$(command -v bash)"
pkg() { return 126; }
export TERMUX_PKG_BIN TERMUX_BASH_BIN
output="$(termux_pkg install cloudflared -y)"
for expected in '<install>' '<cloudflared>' '<-y>'; do
    case "$output" in *"$expected"*) ;; *) echo "fallback lost argument $expected: $output" >&2; exit 1 ;; esac
done
printf '%s\n' 'Termux pkg EACCES fallback test passed'
