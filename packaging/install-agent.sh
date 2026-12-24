#!/data/data/com.termux/files/usr/bin/bash
set -euo pipefail
umask 077

PAIRING_CODE="${1:-}"
API_BASE="https://app.yevqo.cc.cd"
UPDATE_BASE="https://app.yevqo.cc.cd/updates/agent"
PREFIX="${PREFIX:-/data/data/com.termux/files/usr}"
PKG_BIN="$(command -v pkg 2>/dev/null || true)"
BASH_BIN="$(command -v bash 2>/dev/null || true)"
termux_pkg() {
  local status
  pkg "$@" && return 0
  status=$?
  if [ "$status" -ne 126 ] || [ -z "$PKG_BIN" ] || [ -z "$BASH_BIN" ] || [ ! -x "$BASH_BIN" ]; then return "$status"; fi
  "$BASH_BIN" "$PKG_BIN" "$@"
}
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"; unset PAIRING_CODE' EXIT

fail(){ printf 'Yevqo installer: %s\n' "$*" >&2; exit 1; }
[ -n "$PAIRING_CODE" ] || fail "Missing one-time pairing code. Generate a fresh command in Yevqo."
[ "$(uname -m)" = "aarch64" ] || fail "Only Android ARM64 is currently supported."
command -v pkg >/dev/null 2>&1 || fail "Open this command inside Termux."

printf '==> Installing required Termux packages\n'
termux_pkg update -y
termux_pkg install -y ca-certificates curl jq coreutils dpkg php git openssl termux-services
if [ ! -w /sdcard ] && command -v termux-setup-storage >/dev/null 2>&1; then
  printf '==> Requesting Android shared-storage permission\n'
  termux-setup-storage || true
  for attempt in 1 2 3 4 5 6 7 8 9 10; do
    [ -w /sdcard ] && break
    sleep 1
  done
fi
[ -w /sdcard ] || fail "Grant Termux shared-storage access with termux-setup-storage, then run a fresh pairing command."
command -v dpkg-deb >/dev/null 2>&1 || fail "Termux dpkg is unavailable."

printf '==> Verifying the release key supplied by the authenticated pairing command\n'
RELEASE_KEY_ID="${YEVQO_RELEASE_KEY_ID:-}"
RELEASE_PUBLIC_B64="${YEVQO_RELEASE_PUBLIC_KEY:-}"
[ -n "$RELEASE_KEY_ID" ] && [ -n "$RELEASE_PUBLIC_B64" ] || fail "Trusted release key is missing. Generate a fresh pairing command from Yevqo."
printf '%s' "$RELEASE_PUBLIC_B64" | base64 -d > "$TMP/release-public.raw" 2>/dev/null || fail "Release signing public key is malformed."
[ "$(wc -c < "$TMP/release-public.raw" | tr -d ' ')" = "32" ] || fail "Release signing public key has the wrong length."
ACTUAL_KEY_ID="$(sha256sum "$TMP/release-public.raw" | awk '{print substr($1,1,32)}')"
[ "$ACTUAL_KEY_ID" = "$RELEASE_KEY_ID" ] || fail "Release signing key fingerprint mismatch."
TRUST_DIR="$HOME/.config/yevqo/agent"
PINNED_KEY="$TRUST_DIR/agent-release-key.json"
mkdir -p "$TRUST_DIR"
chmod 700 "$HOME/.config" "$HOME/.config/yevqo" "$TRUST_DIR" 2>/dev/null || true
jq -n --arg key_id "$RELEASE_KEY_ID" --arg public_key "$RELEASE_PUBLIC_B64" '{version:1,key_id:$key_id,public_key:$public_key}' > "$TMP/new-pinned-key.json"
if [ -e "$PINNED_KEY" ]; then
  [ "$(jq -er '.key_id' "$PINNED_KEY")" = "$RELEASE_KEY_ID" ] || fail "Agent release signing key changed. Refusing automatic key replacement."
  [ "$(jq -er '.public_key' "$PINNED_KEY")" = "$RELEASE_PUBLIC_B64" ] || fail "Agent release signing public key changed."
else
  # Bash noclobber creates the destination with O_EXCL; unlike ln, this works
  # on Android/Termux filesystems that do not support hard links.
  if (set -o noclobber; cat "$TMP/new-pinned-key.json" > "$PINNED_KEY") 2>/dev/null; then
    chmod 600 "$PINNED_KEY"
  else
    [ -e "$PINNED_KEY" ] || fail "Could not securely pin Agent release signing key."
    [ "$(jq -er '.key_id' "$PINNED_KEY")" = "$RELEASE_KEY_ID" ] || fail "Agent release signing key changed during enrollment."
    [ "$(jq -er '.public_key' "$PINNED_KEY")" = "$RELEASE_PUBLIC_B64" ] || fail "Agent release signing public key changed during enrollment."
  fi
fi
unset YEVQO_RELEASE_KEY_ID YEVQO_RELEASE_PUBLIC_KEY

curl -fL --connect-timeout 20 --max-time 60 --retry 3 "$UPDATE_BASE/latest.json" -o "$TMP/latest.json"
VERSION="$(jq -er '.version' "$TMP/latest.json")" || fail "Published Agent version metadata is invalid."
ASSET="$(jq -er '.filename' "$TMP/latest.json")" || fail "Published Agent filename metadata is invalid."
EXPECTED="$(jq -er '.sha256' "$TMP/latest.json")" || fail "Published Agent checksum metadata is invalid."
PRODUCT="$(jq -er '.product' "$TMP/latest.json")" || fail "Published Agent product metadata is invalid."
ARCH="$(jq -er '.architecture' "$TMP/latest.json")" || fail "Published Agent architecture metadata is invalid."
SIZE="$(jq -er '.size' "$TMP/latest.json")" || fail "Published Agent package size is invalid."
PUBLISHED="$(jq -er '.published_at' "$TMP/latest.json")" || fail "Published Agent publication time is invalid."
KEY_ID="$(jq -er '.key_id' "$TMP/latest.json")" || fail "Published Agent signing key ID is missing."
SIGNATURE="$(jq -er '.signature' "$TMP/latest.json")" || fail "Published Agent signature is missing."
[ "$PRODUCT" = "yevqo-agent" ] || fail "Unsupported Agent release product."
[ "$ARCH" = "aarch64" ] || fail "Unsupported Agent release architecture."
[ "$KEY_ID" = "$RELEASE_KEY_ID" ] || fail "Agent release manifest uses an unpinned signing key."
[ "${#VERSION}" -le 64 ] || fail "Published Agent version is too long."
case "$VERSION" in [0-9]*) ;; *) fail "Invalid Agent version in published metadata." ;; esac
case "$VERSION" in *[!0-9A-Za-z.+:~_-]*) fail "Invalid Agent version characters." ;; esac
[ "$ASSET" = "yevqo_${VERSION}_aarch64.deb" ] || fail "Invalid Agent package filename."
printf '%s' "$EXPECTED" | grep -Eq '^[0-9a-f]{64}$' || fail "Invalid Agent package checksum metadata."
case "$SIZE" in ''|*[!0-9]*) fail "Invalid Agent package size." ;; esac
[ "$SIZE" -gt 0 ] && [ "$SIZE" -le 94371840 ] || fail "Agent package size is outside the allowed range."

printf '%s' "$RELEASE_PUBLIC_B64" | base64 -d > "$TMP/release-public.raw" 2>/dev/null || fail "Release signing public key is malformed."
[ "$(wc -c < "$TMP/release-public.raw" | tr -d ' ')" = "32" ] || fail "Release signing public key has the wrong length."
ACTUAL_KEY_ID="$(sha256sum "$TMP/release-public.raw" | awk '{print substr($1,1,32)}')"
[ "$ACTUAL_KEY_ID" = "$RELEASE_KEY_ID" ] || fail "Release signing key fingerprint mismatch."
{
  printf '\060\052\060\005\006\003\053\145\160\003\041\000'
  cat "$TMP/release-public.raw"
} > "$TMP/release-public.der"
openssl pkey -pubin -inform DER -in "$TMP/release-public.der" -out "$TMP/release-public.pem" >/dev/null 2>&1 || fail "Could not load pinned Ed25519 public key."
printf '%s' "$SIGNATURE" | base64 -d > "$TMP/release-signature.bin" 2>/dev/null || fail "Agent release signature is malformed."
{
  printf 'yevqo:agent-release:v1\n%s\n%s\n%s\n%s\n%s\n%s\n%s\n%s\n' \
    "$PRODUCT" "$VERSION" "$ASSET" "$ARCH" "$EXPECTED" "$SIZE" "$PUBLISHED" "$KEY_ID"
} > "$TMP/release-manifest.canonical"
openssl pkeyutl -verify -pubin -inkey "$TMP/release-public.pem" -rawin -in "$TMP/release-manifest.canonical" -sigfile "$TMP/release-signature.bin" >/dev/null 2>&1 || fail "Agent release Ed25519 signature verification failed."

PACKAGE_URL="$UPDATE_BASE/$ASSET"
curl -fL --connect-timeout 20 --max-time 300 --retry 3 "$PACKAGE_URL" -o "$TMP/$ASSET"
ACTUAL_SIZE="$(wc -c < "$TMP/$ASSET" | tr -d ' ')"
[ "$ACTUAL_SIZE" = "$SIZE" ] || fail "Agent package size does not match signed manifest."
ACTUAL="$(sha256sum "$TMP/$ASSET" | awk '{print $1}')"
[ "$ACTUAL" = "$EXPECTED" ] || fail "Agent package SHA-256 verification failed."
[ "$(dpkg-deb --field "$TMP/$ASSET" Package)" = "yevqo" ] || fail "Unexpected package name."
[ "$(dpkg-deb --field "$TMP/$ASSET" Architecture)" = "$ARCH" ] || fail "Unexpected package architecture."
[ "$(dpkg-deb --field "$TMP/$ASSET" Version)" = "$VERSION" ] || fail "Unexpected package version."

printf '==> Installing Yevqo Agent %s\n' "$VERSION"
YEVQO_NONINTERACTIVE=1 dpkg -i "$TMP/$ASSET"
PRIVATE_ROOT="$PREFIX/var/lib/veltrix-agent"
CONFIG_DIR="$PRIVATE_ROOT/config"
CONFIG_FILE="$CONFIG_DIR/agent.json"
if [ -s "$CONFIG_FILE" ]; then
  fail "An Agent config already exists. Existing credentials were preserved; use the normal reconnect/update flow instead."
fi
mkdir -p "$CONFIG_DIR"
chmod 700 "$PRIVATE_ROOT" "$CONFIG_DIR"
DEVICE_ID="$(od -An -N16 -tx1 /dev/urandom | tr -d ' \n')"
HOSTNAME_VALUE="$(getprop net.hostname 2>/dev/null || hostname 2>/dev/null || echo android-device)"
printf '==> Claiming one-time pairing code\n'
jq -n --arg code "$PAIRING_CODE" --arg device_id "$DEVICE_ID" '{code:$code,device_id:$device_id}' > "$TMP/claim.json"
unset PAIRING_CODE
HTTP_CODE="$(curl -sS --connect-timeout 20 --max-time 60 -H 'Content-Type: application/json' -X POST --data-binary @"$TMP/claim.json" -o "$TMP/claim-response.json" -w '%{http_code}' "$API_BASE/api/device-pairing/claim")" || fail "Could not reach Yevqo Control Plane."
[ "$HTTP_CODE" = "200" ] || fail "$(jq -r '.error // "Pairing code was rejected or expired."' "$TMP/claim-response.json")"
TOKEN="$(jq -er '.token' "$TMP/claim-response.json")"
[ "${#TOKEN}" -eq 64 ] || fail "Control Plane returned an invalid device credential."
SERVER_URL="wss://app.yevqo.cc.cd/ws"
DATA_ROOT="/sdcard/yevqo-agent"
jq -n --arg server_url "$SERVER_URL" --arg token "$TOKEN" --arg device_id "$DEVICE_ID" --arg hostname "$HOSTNAME_VALUE" --arg data_root "$DATA_ROOT" '{server_url:$server_url,token:$token,device_id:$device_id,hostname:$hostname,data_root:$data_root}' > "$CONFIG_FILE"
chmod 600 "$CONFIG_FILE"
unset TOKEN
printf '==> Configuring and starting Agent service\n'
"$PREFIX/bin/yevqo-setup"
printf '\nYevqo Agent installed. Check the Devices page for the Online status.\n'
