#!/bin/sh
set -e
mkdir -p /var/lib/surfmonkey/downloads /var/cache/surfmonkey/browser
chown -R surfmonkey:surfmonkey /var/lib/surfmonkey /var/cache/surfmonkey
# Ubuntu 24.04+ restrict unprivileged user namespaces; the shipped AppArmor
# profile allows them for the unpacked browser so its sandbox keeps working.
if [ -f /etc/apparmor.d/surfmonkey-browser ] && command -v apparmor_parser >/dev/null 2>&1 && [ -d /sys/kernel/security/apparmor ]; then
  apparmor_parser -r -T -W /etc/apparmor.d/surfmonkey-browser >/dev/null 2>&1 || true
fi
# Unpack the browser embedded in the binary now and start it once as the
# service user so the first request does not pay Chromium's first-run costs
# (font cache construction can take 10+ seconds on a fresh host).
if command -v fc-cache >/dev/null 2>&1; then
  fc-cache -f >/dev/null 2>&1 || true
fi
if runuser -u surfmonkey -- /usr/bin/surfmonkey browser install --warm --config /etc/surfmonkey/config.yaml >/dev/null 2>&1; then
  :
else
  echo "surfmonkey: the embedded browser will be unpacked on first start" >&2
fi
if command -v systemctl >/dev/null 2>&1; then
  systemctl daemon-reload >/dev/null 2>&1 || true
  if [ "$1" = "configure" ] || [ "$1" = "1" ]; then
    systemctl enable surfmonkey.service >/dev/null 2>&1 || true
  fi
  if systemctl is-active --quiet surfmonkey.service; then
    systemctl restart surfmonkey.service >/dev/null 2>&1 || true
  fi
fi
echo "surfmonkey installed. Start it with: sudo systemctl start surfmonkey"
exit 0
