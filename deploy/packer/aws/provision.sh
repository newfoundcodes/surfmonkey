#!/usr/bin/env bash
# Provisions the build machine of the Surfmonkey AMI. Packer runs it as root
# (surfmonkey.pkr.hcl), after copying files/ to /tmp/surfmonkey-files.
#
# Inputs, in the environment:
#   SURFMONKEY_VERSION      release to install, such as 1.0.0
#   SURFMONKEY_DEB_SHA256   expected SHA-256 of the .deb (optional)
set -euo pipefail

: "${SURFMONKEY_VERSION:?SURFMONKEY_VERSION is not set}"
files="${SURFMONKEY_FILES:-/tmp/surfmonkey-files}"
export DEBIAN_FRONTEND=noninteractive

arch=$(dpkg --print-architecture)
deb="surfmonkey_${SURFMONKEY_VERSION}-1_${arch}.deb"
base="https://github.com/newfoundcodes/surfmonkey/releases/download/v${SURFMONKEY_VERSION}"

# The first boot of the build machine is still running cloud-init, which holds
# the package manager's lock for a while.
cloud-init status --wait >/dev/null || true

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
cd "$work"

echo "==> downloading $deb"
curl -fsSL --retry 5 -O "$base/$deb"
want="${SURFMONKEY_DEB_SHA256:-}"
if [ -z "$want" ]; then
  echo "==> no checksum given: reading SHA256SUMS from the release"
  curl -fsSL --retry 5 -O "$base/SHA256SUMS"
  want=$(awk -v f="$deb" '$2 == f { print $1 }' SHA256SUMS)
  [ -n "$want" ] || { echo "SHA256SUMS has no entry for $deb" >&2; exit 1; }
fi
echo "$want  $deb" | sha256sum -c -

echo "==> installing"
apt-get update -y
apt-get install -y "./$deb"

echo "==> first-boot pieces"
install -d /etc/systemd/system/surfmonkey.service.d /var/lib/cloud/scripts/per-instance
install -m 0644 "$files/05-instance.conf" /etc/systemd/system/surfmonkey.service.d/05-instance.conf
install -m 0755 "$files/surfmonkey-instance-key" /var/lib/cloud/scripts/per-instance/10-surfmonkey-key
systemctl daemon-reload
systemctl enable surfmonkey

echo "==> smoke test: start the service and render a page"
systemctl start surfmonkey
ready=
for _ in $(seq 1 60); do
  if curl -fsS http://127.0.0.1:9876/readyz >/dev/null 2>&1; then ready=1; break; fi
  sleep 1
done
if [ -z "$ready" ]; then
  journalctl -u surfmonkey --no-pager | tail -40 >&2
  echo "the service did not become ready" >&2
  exit 1
fi
curl -fsS -o shot.png "http://127.0.0.1:9876/api/v1/screenshot?url=https://example.com"
# A PNG starts with the byte 0x89 and the letters PNG.
[ "$(head -c 4 shot.png | tail -c 3)" = "PNG" ] || { echo "the screenshot is not a PNG" >&2; exit 1; }
curl -fsS http://127.0.0.1:9876/api/v1/system/info >/dev/null
systemctl stop surfmonkey

echo "==> cleaning up"
# What the smoke test left behind, and everything that makes this machine
# different from the next one launched from the image.
find /var/lib/surfmonkey -mindepth 1 -delete
rm -f /etc/surfmonkey/instance.env
apt-get clean
rm -rf /var/lib/apt/lists/* /tmp/surfmonkey-files
cloud-init clean --logs --seed
rm -f /etc/ssh/ssh_host_* /root/.ssh/authorized_keys /home/ubuntu/.ssh/authorized_keys
find /var/log -type f -exec truncate -s 0 {} +
rm -f /var/lib/systemd/random-seed
history -c 2>/dev/null || true
