#!/data/data/com.termux/files/usr/bin/bash
set -euo pipefail

PREFIX="${PREFIX:-/data/data/com.termux/files/usr}"
PACKAGE="yevqo"
CONFIG="${YEVQO_AGENT_CONFIG:-$PREFIX/var/lib/veltrix-agent/config/agent.json}"
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

command -v curl >/dev/null || { echo "Install curl: pkg install curl" >&2; exit 1; }
command -v jq >/dev/null || { echo "Install jq: pkg install jq" >&2; exit 1; }
command -v dpkg-deb >/dev/null || { echo "dpkg-deb is unavailable" >&2; exit 1; }
[ "$(uname -m)" = "aarch64" ] || { echo "Yevqo Agent requires Android ARM64" >&2; exit 1; }

# Prefer an explicit override; otherwise derive the Control Plane origin from
# the Agent's configured ws(s):// URL. No GitHub Release lookup is used.
if [ -n "${YEVQO_UPDATE_BASE_URL:-}" ]; then
  BASE="${YEVQO_UPDATE_BASE_URL%/}"
else
  [ -f "$CONFIG" ] || { echo "Agent config not found: $CONFIG" >&2; exit 1; }
  SERVER_URL="$(jq -er '.server_url' "$CONFIG")"
  case "$SERVER_URL" in
    wss://*) HOST="${SERVER_URL#wss://}"; HOST="${HOST%%/*}"; BASE="https://$HOST" ;;
    ws://*) HOST="${SERVER_URL#ws://}"; HOST="${HOST%%/*}"; BASE="http://$HOST" ;;
    https://*) HOST="${SERVER_URL#https://}"; HOST="${HOST%%/*}"; BASE="https://$HOST" ;;
    http://*) HOST="${SERVER_URL#http://}"; HOST="${HOST%%/*}"; BASE="http://$HOST" ;;
    *) echo "Unsupported Agent server_url scheme" >&2; exit 1 ;;
  esac
fi

CURRENT="$(dpkg-query -W -f='${Version}' "$PACKAGE" 2>/dev/null || true)"
TRUST_DIR="${XDG_CONFIG_HOME:-$HOME/.config}/yevqo/agent"
PINNED_RELEASE_KEY="$TRUST_DIR/agent-release-key.json"
VERIFIER="$PREFIX/bin/yevqo-verify-release"
[ -x "$VERIFIER" ] || { echo "Signed release verifier is missing; reinstall a current Yevqo Agent package." >&2; exit 1; }
[ -s "$PINNED_RELEASE_KEY" ] || { echo "Agent has not pinned its Control Plane release key yet; connect it before updating." >&2; exit 1; }
command -v openssl >/dev/null 2>&1 || { echo "Install openssl before verifying signed Agent updates." >&2; exit 1; }

curl -fsSL --connect-timeout 20 --max-time 60 --retry 3 "$BASE/updates/agent/latest.json" -o "$TMP/latest.json"
LATEST="$(jq -er '.version' "$TMP/latest.json")"
ASSET="$(jq -er '.filename' "$TMP/latest.json")"
case "$ASSET" in yevqo_*_aarch64.deb) ;; *) echo "Invalid Agent package filename from update server" >&2; exit 1 ;; esac

if [ -n "$CURRENT" ] && dpkg --compare-versions "$LATEST" le "$CURRENT"; then
  echo "Yevqo Agent is up to date ($CURRENT)."
  exit 0
fi

curl -fL --connect-timeout 20 --max-time 600 --retry 3 --progress-bar "$BASE/updates/agent/$ASSET" -o "$TMP/$ASSET"
"$VERIFIER" "$TMP/latest.json" "$TMP/$ASSET" "$PINNED_RELEASE_KEY"

echo "Installing Yevqo Agent $LATEST (current: ${CURRENT:-not registered})"
YEVQO_NONINTERACTIVE=1 dpkg -i "$TMP/$ASSET"
if command -v sv >/dev/null 2>&1 && { [ -d "$PREFIX/var/service/yevqo" ] || [ -L "$PREFIX/var/service/yevqo" ]; }; then
  sv restart yevqo >/dev/null 2>&1 || sv up yevqo >/dev/null 2>&1 || true
fi
echo "Yevqo Agent updated to $LATEST. Existing Agent configuration and data were preserved."
