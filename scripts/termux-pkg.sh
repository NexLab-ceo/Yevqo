#!/data/data/com.termux/files/usr/bin/bash
# Termux pkg is Bash; bypass only its denied shebang, not its interpreter.
# TERMUX_BASH_BIN and TERMUX_PKG_BIN are overridable for deterministic tests.
TERMUX_BASH_BIN="${TERMUX_BASH_BIN:-$(command -v bash 2>/dev/null || true)}"
TERMUX_PKG_BIN="${TERMUX_PKG_BIN:-$(command -v pkg 2>/dev/null || true)}"

termux_pkg() {
    if pkg "$@"; then
        return 0
    else
        local status=$?
        if [ "$status" -ne 126 ] || [ -z "$TERMUX_PKG_BIN" ] || [ -z "$TERMUX_BASH_BIN" ] || [ ! -x "$TERMUX_BASH_BIN" ]; then
            return "$status"
        fi
        "$TERMUX_BASH_BIN" "$TERMUX_PKG_BIN" "$@"
    fi
}
