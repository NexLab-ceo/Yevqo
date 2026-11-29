#!/data/data/com.termux/files/usr/bin/bash
# Termux package launcher: retry only an OS-level execution-denied result.
# TERMUX_SYSTEM_SHELL is overridable for deterministic tests.
TERMUX_SYSTEM_SHELL="${TERMUX_SYSTEM_SHELL:-/system/bin/sh}"
TERMUX_PKG_BIN="${TERMUX_PKG_BIN:-$(command -v pkg 2>/dev/null || true)}"

termux_pkg() {
    if pkg "$@"; then
        return 0
    else
        local status=$?
        if [ "$status" -ne 126 ] || [ -z "$TERMUX_PKG_BIN" ] || [ ! -x "$TERMUX_SYSTEM_SHELL" ]; then
            return "$status"
        fi
        "$TERMUX_SYSTEM_SHELL" "$TERMUX_PKG_BIN" "$@"
    fi
}
