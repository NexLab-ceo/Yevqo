#!/data/data/com.termux/files/usr/bin/bash
set -euo pipefail

fail() { printf 'Yevqo release verification: %s\n' "$*" >&2; exit 1; }
[ "$#" -eq 3 ] || fail "usage: yevqo-verify-release MANIFEST.json PACKAGE.deb PINNED-KEY.json"
MANIFEST="$1"
PACKAGE="$2"
PINNED_KEY="$3"
for tool in jq openssl base64 sha256sum dpkg-deb; do command -v "$tool" >/dev/null 2>&1 || fail "required tool is missing: $tool"; done
[ -s "$MANIFEST" ] || fail "release manifest is missing"
[ -s "$PACKAGE" ] || fail "Agent package is missing"
[ -s "$PINNED_KEY" ] || fail "no pinned Agent release key; reconnect this Agent to its Control Plane first"

VERSION="$(jq -er '.version' "$MANIFEST")" || fail "manifest version is missing"
FILENAME="$(jq -er '.filename' "$MANIFEST")" || fail "manifest filename is missing"
PRODUCT="$(jq -er '.product' "$MANIFEST")" || fail "manifest product is missing"
ARCH="$(jq -er '.architecture' "$MANIFEST")" || fail "manifest architecture is missing"
DIGEST="$(jq -er '.sha256' "$MANIFEST")" || fail "manifest digest is missing"
SIZE="$(jq -er '.size' "$MANIFEST")" || fail "manifest size is missing"
PUBLISHED="$(jq -er '.published_at' "$MANIFEST")" || fail "manifest publication time is missing"
KEY_ID="$(jq -er '.key_id' "$MANIFEST")" || fail "manifest signing key ID is missing"
SIGNATURE="$(jq -er '.signature' "$MANIFEST")" || fail "manifest signature is missing"
PINNED_ID="$(jq -er '.key_id' "$PINNED_KEY")" || fail "pinned key ID is invalid"
PUBLIC_B64="$(jq -er '.public_key' "$PINNED_KEY")" || fail "pinned public key is missing"

[ "$PRODUCT" = "yevqo-agent" ] || fail "unsupported release product"
case "$VERSION" in [0-9]*) ;; *) fail "invalid version" ;; esac
case "$VERSION" in *[!0-9A-Za-z.+:~_-]*) fail "invalid version characters" ;; esac
[ "$FILENAME" = "yevqo_${VERSION}_aarch64.deb" ] || fail "invalid package filename"
[ "$ARCH" = "aarch64" ] || fail "unsupported package architecture"
printf '%s' "$DIGEST" | grep -Eq '^[0-9a-f]{64}$' || fail "invalid SHA-256 digest"
case "$SIZE" in ''|*[!0-9]*) fail "invalid package size" ;; esac
[ "$SIZE" -gt 0 ] && [ "$SIZE" -le 94371840 ] || fail "package size is outside the allowed range"
[ "$KEY_ID" = "$PINNED_ID" ] || fail "manifest was signed by an unpinned key"

TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT
printf '%s' "$PUBLIC_B64" | base64 -d > "$TMP/public.raw" 2>/dev/null || fail "pinned public key is malformed"
[ "$(wc -c < "$TMP/public.raw" | tr -d ' ')" = "32" ] || fail "pinned public key has the wrong length"
ACTUAL_KEY_ID="$(sha256sum "$TMP/public.raw" | awk '{print substr($1,1,32)}')"
[ "$ACTUAL_KEY_ID" = "$PINNED_ID" ] || fail "pinned key fingerprint does not match"
{
  printf '\\060\\052\\060\\005\\006\\003\\053\\145\\160\\003\\041\\000'
  cat "$TMP/public.raw"
} > "$TMP/public.der"
openssl pkey -pubin -inform DER -in "$TMP/public.der" -out "$TMP/public.pem" >/dev/null 2>&1 || fail "could not load pinned Ed25519 public key"
printf '%s' "$SIGNATURE" | base64 -d > "$TMP/signature.bin" 2>/dev/null || fail "manifest signature is malformed"
{
  printf 'yevqo-agent-release-v1\n%s\n%s\n%s\n%s\n%s\n%s\n%s\n%s\n' \
    "$PRODUCT" "$VERSION" "$FILENAME" "$ARCH" "$DIGEST" "$SIZE" "$PUBLISHED" "$KEY_ID"
} > "$TMP/manifest.canonical"
openssl pkeyutl -verify -pubin -inkey "$TMP/public.pem" -rawin -in "$TMP/manifest.canonical" -sigfile "$TMP/signature.bin" >/dev/null 2>&1 || fail "release manifest signature is invalid"

ACTUAL_SIZE="$(wc -c < "$PACKAGE" | tr -d ' ')"
[ "$ACTUAL_SIZE" = "$SIZE" ] || fail "downloaded package size does not match signed manifest"
ACTUAL_DIGEST="$(sha256sum "$PACKAGE" | awk '{print $1}')"
[ "$ACTUAL_DIGEST" = "$DIGEST" ] || fail "downloaded package digest does not match signed manifest"
[ "$(dpkg-deb --field "$PACKAGE" Package)" = "yevqo" ] || fail "unexpected Debian package name"
[ "$(dpkg-deb --field "$PACKAGE" Architecture)" = "$ARCH" ] || fail "unexpected Debian package architecture"
[ "$(dpkg-deb --field "$PACKAGE" Version)" = "$VERSION" ] || fail "Debian package version does not match signed manifest"
printf 'Verified Yevqo Agent %s (Ed25519 key %s)\n' "$VERSION" "$KEY_ID"
