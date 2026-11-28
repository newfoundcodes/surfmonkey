#!/usr/bin/env bash
# old-system-smoke.sh DIR: inside a container of an old Debian or Ubuntu (the Canary workflow starts one), install the
# .deb package in DIR the way a user does, with apt resolving its dependencies from that release, then have the embedded
# browser start and render as the service user. What it answers is whether the browser that Google builds, and the
# libraries the package asks for, work on the oldest systems the package is meant for.
#
# The only network it needs is the release's package repositories. It prints the glibc of the system and the newest glibc
# the browser asks for, so that a Chrome that moves the floor shows up in the log before it breaks a system.
set -euo pipefail

dir="${1:?usage: old-system-smoke.sh DIR}"
export DEBIAN_FRONTEND=noninteractive

# shellcheck disable=SC1091
. /etc/os-release
glibc="$(ldd --version | head -n1 | awk '{print $NF}')"
echo "--- ${PRETTY_NAME}, glibc ${glibc}"

apt_update() {
  if apt-get update -qq; then
    return 0
  fi
  # A release that has reached the end of its life moves its repositories to the archive.
  echo "the repositories of ${PRETTY_NAME} did not answer: trying the archive"
  case "${ID}" in
    debian)
      sed -i -e 's|deb.debian.org|archive.debian.org|g' -e 's|security.debian.org/debian-security|archive.debian.org/debian-security|g' -e '/-updates/d' /etc/apt/sources.list
      ;;
    ubuntu)
      sed -i -e 's|archive.ubuntu.com|old-releases.ubuntu.com|g' -e 's|security.ubuntu.com|old-releases.ubuntu.com|g' /etc/apt/sources.list
      ;;
  esac
  apt-get -o Acquire::Check-Valid-Until=false update -qq
}

diagnose() {
  echo "::group::what the browser needs of this system"
  local browser
  browser="$(find /var/cache/surfmonkey/browser -type f \( -name chrome-headless-shell -o -name chrome \) 2>/dev/null | head -n1)"
  if [ -z "${browser}" ]; then
    echo "the browser was not unpacked"
  else
    echo "browser: ${browser}"
    ldd "${browser}" 2>&1 | grep -E "not found" || echo "every library of the browser was found"
  fi
  echo "::endgroup::"
}
on_exit() {
  local status=$?
  if [ "${status}" -ne 0 ]; then
    diagnose
  fi
}
trap on_exit EXIT

apt_update
apt-get install -y -qq --no-install-recommends ca-certificates fontconfig util-linux >/dev/null

pkg="$(find "${dir}" -maxdepth 1 -name '*.deb' | head -n1)"
[ -n "${pkg}" ] || { echo "no .deb in ${dir}" >&2; exit 1; }
echo "--- installing ${pkg##*/}"
apt-get install -y -qq --no-install-recommends "${pkg}" 2>&1 | tee /tmp/install.log
# The post-install script unpacks and verifies the browser and says so.
grep -F "surfmonkey: embedded browser" /tmp/install.log | grep -F "unpacked and verified"

browser="$(find /var/cache/surfmonkey/browser -type f \( -name chrome-headless-shell -o -name chrome \) | head -n1)"
[ -n "${browser}" ] || { echo "the browser was not unpacked by the package" >&2; exit 1; }
# The newest symbol version in the executable is the oldest glibc it runs on. No binutils needed to read it.
newest="$(grep -a -o 'GLIBC_2\.[0-9]*' "${browser}" | sort -Vu | tail -n1)"
echo "--- the newest glibc the browser asks for: ${newest:-none} (this system has ${glibc})"

# Run it as the service user, without the sandbox: a container does not allow the user namespaces that it needs, and
# this is about the libraries, not about isolation.
sm() { runuser -u surfmonkey -- env SURFMONKEY_BROWSER_NO_SANDBOX=true /usr/bin/surfmonkey "$@" --config /etc/surfmonkey/config.yaml; }
sm version
sm browser verify
# launch, render and screenshot: it exits with an error when any of them fails.
sm doctor
echo "--- ${PRETTY_NAME}: the package installs and the browser renders"
