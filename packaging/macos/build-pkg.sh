#!/usr/bin/env bash
# Builds a signed-or-unsigned macOS installer package.
# Usage: build-pkg.sh <version> <arch: amd64|arm64|universal> <binary> <output.pkg>
set -euo pipefail
VERSION="${1:?version}"
ARCH="${2:?arch}"
BINARY="${3:?binary}"
OUTPUT="${4:?output}"
HERE="$(cd "$(dirname "$0")" && pwd)"
ROOT="$(mktemp -d)"
trap 'rm -rf "$ROOT"' EXIT
NUMERIC="${VERSION#v}"
NUMERIC="${NUMERIC%%-*}"
NUMERIC="${NUMERIC%%+*}"
case "$ARCH" in
  amd64) HOSTARCHS="x86_64" ;;
  arm64) HOSTARCHS="arm64" ;;
  universal) HOSTARCHS="x86_64,arm64" ;;
  *) echo "unknown arch $ARCH" >&2; exit 1 ;;
esac

mkdir -p "$ROOT/pkgroot/usr/local/bin" "$ROOT/pkgroot/usr/local/etc/surfmonkey" "$ROOT/pkgroot/Library/LaunchDaemons" "$ROOT/resources"
install -m 0755 "$BINARY" "$ROOT/pkgroot/usr/local/bin/surfmonkey"
install -m 0644 "$HERE/config.yaml" "$ROOT/pkgroot/usr/local/etc/surfmonkey/config.yaml.default"
install -m 0644 "$HERE/io.github.newfoundcodes.surfmonkey.plist" "$ROOT/pkgroot/Library/LaunchDaemons/io.github.newfoundcodes.surfmonkey.plist"
# Manual pages and the zsh completion (generated from the command table: make cli-docs).
mkdir -p "$ROOT/pkgroot/usr/local/share/man/man1" "$ROOT/pkgroot/usr/local/share/zsh/site-functions"
install -m 0644 "$HERE"/../linux/man/*.1 "$ROOT/pkgroot/usr/local/share/man/man1/"
install -m 0644 "$HERE/../linux/completions/_surfmonkey" "$ROOT/pkgroot/usr/local/share/zsh/site-functions/_surfmonkey"
cp "$HERE/resources/"*.html "$ROOT/resources/"
cp "$HERE/../../LICENSE" "$ROOT/resources/license.txt"
sed -e "s/@VERSION@/$NUMERIC/g" -e "s/@ARCHS@/$HOSTARCHS/g" "$HERE/Distribution.xml" > "$ROOT/Distribution.xml"

pkgbuild --root "$ROOT/pkgroot" \
  --identifier io.github.newfoundcodes.surfmonkey \
  --version "$NUMERIC" \
  --scripts "$HERE/scripts" \
  --install-location / \
  "$ROOT/surfmonkey-component.pkg"

PRODUCT_ARGS=(--distribution "$ROOT/Distribution.xml" --package-path "$ROOT" --resources "$ROOT/resources")
if [ -n "${MACOS_INSTALLER_IDENTITY:-}" ]; then
  PRODUCT_ARGS+=(--sign "$MACOS_INSTALLER_IDENTITY")
fi
mkdir -p "$(dirname "$OUTPUT")"
productbuild "${PRODUCT_ARGS[@]}" "$OUTPUT"
echo "built $OUTPUT ($ARCH, version $NUMERIC)"
