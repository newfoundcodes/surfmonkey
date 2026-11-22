#!/usr/bin/env bash
# Recomputes vendorHash in packaging/nix/package.nix: run it after go.mod or
# go.sum changed (CI fails with "hash mismatch" until it is). Extra arguments go
# to nix build, for example --override-input nixpkgs path:/some/nixpkgs.
#
#   packaging/nix/update-vendor-hash.sh
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
file=packaging/nix/package.nix
nix=(nix --extra-experimental-features "nix-command flakes" build .#slim --no-link "$@")

backup="$(mktemp)"
log="$(mktemp)"
cp "$file" "$backup"
trap 'rm -f "$backup" "$log"' EXIT
sed -i -E 's|^( *vendorHash = ).*;|\1lib.fakeHash;|' "$file"
# With the placeholder the build must fail in the fixed-output derivation of the
# modules, and say which hash it got.
if "${nix[@]}" 2>"$log"; then
  cp "$backup" "$file"
  echo "the build succeeded with a placeholder hash: is vendorHash still used?" >&2
  exit 1
fi
hash="$(sed -nE 's/^[[:space:]]*got:[[:space:]]*(sha256-[A-Za-z0-9+/=]+).*/\1/p' "$log" | head -n 1)"
if [ -z "$hash" ]; then
  cp "$backup" "$file"
  cat "$log" >&2
  echo "could not find the hash in the output of nix build; vendorHash is unchanged" >&2
  exit 1
fi
sed -i -E "s|^( *vendorHash = ).*;|\1\"$hash\";|" "$file"
echo "vendorHash = \"$hash\""
"${nix[@]}"
