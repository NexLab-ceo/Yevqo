#!/usr/bin/env bash
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
VERIFY="$ROOT/scripts/verify-agent-release.sh"
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT
command -v openssl >/dev/null
command -v jq >/dev/null
command -v dpkg-deb >/dev/null

openssl genpkey -algorithm ED25519 -out "$TMP/private.pem" >/dev/null 2>&1
openssl pkey -in "$TMP/private.pem" -pubout -outform DER -out "$TMP/public.der"
tail -c 32 "$TMP/public.der" > "$TMP/public.raw"
PUBLIC="$(base64 -w0 "$TMP/public.raw")"
KEY_ID="$(sha256sum "$TMP/public.raw" | awk '{print substr($1,1,32)}')"
jq -n --arg key_id "$KEY_ID" --arg public_key "$PUBLIC" '{version:1,key_id:$key_id,public_key:$public_key}' > "$TMP/pinned.json"

mkdir -p "$TMP/pkg/DEBIAN" "$TMP/pkg/data/data/com.termux/files/usr/bin"
cat > "$TMP/pkg/DEBIAN/control" <<'CONTROL'
Package: yevqo
Version: 1.2.3
Architecture: aarch64
Maintainer: Yevqo
Description: Test Agent package
CONTROL
printf 'test-agent-payload\n' > "$TMP/pkg/data/data/com.termux/files/usr/bin/yevqo"
dpkg-deb --build --root-owner-group "$TMP/pkg" "$TMP/yevqo_1.2.3_aarch64.deb" >/dev/null
DIGEST="$(sha256sum "$TMP/yevqo_1.2.3_aarch64.deb" | awk '{print $1}')"
SIZE="$(wc -c < "$TMP/yevqo_1.2.3_aarch64.deb" | tr -d ' ')"
PUBLISHED="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
printf 'yevqo-agent-release-v1\n%s\n%s\n%s\n%s\n%s\n%s\n%s\n%s\n' \
  "yevqo-agent" "1.2.3" "yevqo_1.2.3_aarch64.deb" "aarch64" "$DIGEST" "$SIZE" "$PUBLISHED" "$KEY_ID" > "$TMP/canonical"
openssl pkeyutl -sign -inkey "$TMP/private.pem" -rawin -in "$TMP/canonical" -out "$TMP/signature.bin"
SIGNATURE="$(base64 -w0 "$TMP/signature.bin")"
jq -n --arg product "yevqo-agent" --arg version "1.2.3" --arg filename "yevqo_1.2.3_aarch64.deb" \
  --arg architecture "aarch64" --arg sha256 "$DIGEST" --argjson size "$SIZE" \
  --arg published_at "$PUBLISHED" --arg key_id "$KEY_ID" --arg signature "$SIGNATURE" \
  '{product:$product,version:$version,filename:$filename,architecture:$architecture,sha256:$sha256,size:$size,published_at:$published_at,key_id:$key_id,signature:$signature}' > "$TMP/manifest.json"

"$VERIFY" "$TMP/manifest.json" "$TMP/yevqo_1.2.3_aarch64.deb" "$TMP/pinned.json"
cp "$TMP/manifest.json" "$TMP/tampered.json"
jq '.version = "1.2.4"' "$TMP/tampered.json" > "$TMP/tampered.next.json"
if "$VERIFY" "$TMP/tampered.next.json" "$TMP/yevqo_1.2.3_aarch64.deb" "$TMP/pinned.json" >/dev/null 2>&1; then
  echo "Tampered release manifest was accepted" >&2
  exit 1
fi
printf 'tampered-package' >> "$TMP/yevqo_1.2.3_aarch64.deb"
if "$VERIFY" "$TMP/manifest.json" "$TMP/yevqo_1.2.3_aarch64.deb" "$TMP/pinned.json" >/dev/null 2>&1; then
  echo "Tampered Agent package was accepted" >&2
  exit 1
fi
echo "Signed Agent release verification tests passed."
