# shellcheck shell=bash
# Helpers shared by build-apt.sh and build-yum.sh. Sourced, not executed.

die() {
  echo "error: $*" >&2
  exit 1
}

need() {
  local c
  for c in "$@"; do
    command -v "$c" >/dev/null 2>&1 || die "$c is required but not installed"
  done
}

# prepare_signing KEY: checks that the secret key is available and prepares
# the gpg command line in the GPG array. GPG_PASSPHRASE, when set, unlocks a
# protected key through a temporary 0600 file that is removed on exit; GNUPGHOME
# selects the keyring as usual.
prepare_signing() {
  KEY="$1"
  [ -n "$KEY" ] || die "no signing key: pass --key or set GPG_KEY_ID"
  gpg --batch --list-secret-keys "$KEY" >/dev/null 2>&1 || die "no secret key '$KEY' in the keyring (GNUPGHOME=${GNUPGHOME:-~/.gnupg})"
  GPG=(gpg --batch --yes --no-tty --local-user "$KEY" --digest-algo SHA512)
  PASSFILE=
  if [ -n "${GPG_PASSPHRASE:-}" ]; then
    PASSFILE="$(mktemp)"
    chmod 600 "$PASSFILE"
    printf '%s' "$GPG_PASSPHRASE" >"$PASSFILE"
    trap 'rm -f "$PASSFILE"' EXIT
    GPG+=(--pinentry-mode loopback --passphrase-file "$PASSFILE")
  fi
}

# export_public_key OUT-DIR: writes the public half of the signing key where
# clients download it from.
export_public_key() {
  gpg --batch --export "$KEY" >"$1/surfmonkey-archive-keyring.gpg"
  gpg --batch --armor --export "$KEY" >"$1/surfmonkey-archive-keyring.asc"
  [ -s "$1/surfmonkey-archive-keyring.asc" ] || die "could not export the public key of '$KEY'"
}
