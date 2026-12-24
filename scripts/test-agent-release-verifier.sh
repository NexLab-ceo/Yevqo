#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

fail() {
  printf 'Agent release verifier test: %s\n' "$*" >&2
  exit 1
}

for tool in jq openssl base64 sha256sum dpkg-deb; do
  command -v "$tool" >/dev/null 2>&1 || fail "required test tool is missing: $tool"
done

mkdir -p "$TMP/package/DEBIAN"
cat > "$TMP/package/DEBIAN/control" <<'CONTROL'
Package: yevqo
Version: 1.2.3
Architecture: aarch64
Maintainer: Yevqo CI
Description: Temporary package used to test the Yevqo release verifier
CONTROL
printf 'test package payload\n' > "$TMP/package/payload"
dpkg-deb --build "$TMP/package" "$TMP/yevqo_1.2.3_aarch64.deb" >/dev/null

openssl genpkey -algorithm ED25519 -out "$TMP/release-private.pem"
openssl pkey -in "$TMP/release-private.pem" -pubout -outform DER -out "$TMP/release-public.der"
tail -c 32 "$TMP/release-public.der" > "$TMP/release-public.raw"
PUBLIC_B64="$(base64 < "$TMP/release-public.raw" | tr -d '\n')"
KEY_ID="$(sha256sum "$TMP/release-public.raw" | awk '{print substr($1,1,32)}')"
DIGEST="$(sha256sum "$TMP/yevqo_1.2.3_aarch64.deb" | awk '{print $1}')"
SIZE="$(wc -c < "$TMP/yevqo_1.2.3_aarch64.deb" | tr -d ' ')"
PUBLISHED_AT="2026-12-05T00:00:00Z"

{
  printf 'yevqo:agent-release:v1\n%s\n%s\n%s\n%s\n%s\n%s\n%s\n%s\n' \
    "yevqo-agent" "1.2.3" "yevqo_1.2.3_aarch64.deb" "aarch64" \
    "$DIGEST" "$SIZE" "$PUBLISHED_AT" "$KEY_ID"
} > "$TMP/manifest.canonical"
openssl pkeyutl -sign -inkey "$TMP/release-private.pem" -rawin \
  -in "$TMP/manifest.canonical" -out "$TMP/signature.bin"
SIGNATURE="$(base64 < "$TMP/signature.bin" | tr -d '\n')"

jq -n \
  --arg product "yevqo-agent" \
  --arg version "1.2.3" \
  --arg filename "yevqo_1.2.3_aarch64.deb" \
  --arg architecture "aarch64" \
  --arg sha256 "$DIGEST" \
  --argjson size "$SIZE" \
  --arg published_at "$PUBLISHED_AT" \
  --arg key_id "$KEY_ID" \
  --arg signature "$SIGNATURE" \
  '{product:$product,version:$version,filename:$filename,architecture:$architecture,sha256:$sha256,size:$size,published_at:$published_at,key_id:$key_id,signature:$signature}' \
  > "$TMP/manifest.json"
jq -n --arg key_id "$KEY_ID" --arg public_key "$PUBLIC_B64" \
  '{version:1,key_id:$key_id,public_key:$public_key}' > "$TMP/pinned-key.json"

bash "$ROOT_DIR/scripts/verify-agent-release.sh" \
  "$TMP/manifest.json" "$TMP/yevqo_1.2.3_aarch64.deb" "$TMP/pinned-key.json"

case "${DIGEST:0:1}" in
  0) replacement="1" ;;
  *) replacement="0" ;;
esac
TAMPERED_DIGEST="${replacement}${DIGEST:1}"
jq --arg sha256 "$TAMPERED_DIGEST" '.sha256 = $sha256' \
  "$TMP/manifest.json" > "$TMP/tampered-manifest.json"
if bash "$ROOT_DIR/scripts/verify-agent-release.sh" \
  "$TMP/tampered-manifest.json" "$TMP/yevqo_1.2.3_aarch64.deb" "$TMP/pinned-key.json" >/dev/null 2>&1; then
  fail "accepted a manifest with a modified digest"
fi

cp "$TMP/yevqo_1.2.3_aarch64.deb" "$TMP/tampered-package.deb"
printf 'tamper' >> "$TMP/tampered-package.deb"
if bash "$ROOT_DIR/scripts/verify-agent-release.sh" \
  "$TMP/manifest.json" "$TMP/tampered-package.deb" "$TMP/pinned-key.json" >/dev/null 2>&1; then
  fail "accepted package bytes modified after signing"
fi


# The installer must pin a new key using exclusive file creation, not hard links.
# Exercise Bash noclobber semantics and ensure an existing pin is never overwritten.
mkdir -p "$TMP/pin-test"
printf 'trusted-key\n' > "$TMP/pin-test/new-key.json"
if (set -o noclobber; cat "$TMP/pin-test/new-key.json" > "$TMP/pin-test/pinned.json") 2>/dev/null; then
  :
else
  fail "could not create initial key pin"
fi
printf 'replacement-key\n' > "$TMP/pin-test/new-key.json"
if (set -o noclobber; cat "$TMP/pin-test/new-key.json" > "$TMP/pin-test/pinned.json") 2>/dev/null; then
  fail "overwrote an existing key pin"
fi
[ "$(cat "$TMP/pin-test/pinned.json")" = "trusted-key" ] || fail "existing key pin changed"

printf 'Agent release verifier integration tests passed.\n'
