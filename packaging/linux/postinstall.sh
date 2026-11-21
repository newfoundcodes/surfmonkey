#!/bin/sh
set -e
mkdir -p /var/lib/surfmonkey/downloads /var/cache/surfmonkey/browser
chown -R surfmonkey:surfmonkey /var/lib/surfmonkey /var/cache/surfmonkey
# Ubuntu 24.04+ restrict unprivileged user namespaces; the shipped AppArmor
# profile allows them for the unpacked browser so its sandbox keeps working.
if [ -f /etc/apparmor.d/surfmonkey-browser ] && command -v apparmor_parser >/dev/null 2>&1 && [ -d /sys/kernel/security/apparmor ]; then
  apparmor_parser -r -T -W /etc/apparmor.d/surfmonkey-browser >/dev/null 2>&1 || true
fi
# Unpack the browser embedded in the binary now, check it, and start it once
# as the service user so the first request does not pay Chromium's first-run
# costs (font cache construction can take 10+ seconds on a fresh host). What
# happened is printed, so it ends up in the package manager's log; none of it
# can fail the installation.
if command -v fc-cache >/dev/null 2>&1; then
  fc-cache -f >/dev/null 2>&1 || true
fi
sm() { runuser -u surfmonkey -- /usr/bin/surfmonkey "$@" --config /etc/surfmonkey/config.yaml; }
if out="$(sm browser install 2>&1)"; then
  if report="$(sm browser verify 2>&1)"; then
    version="$(printf '%s\n' "$report" | awk '$1 == "version" { print $2 }')"
    echo "surfmonkey: embedded browser ${version} unpacked and verified"
    if sm browser install --warm >/dev/null 2>&1; then
      echo "surfmonkey: browser warmed up, the first request will be fast"
    else
      echo "surfmonkey: the browser could not be started; run 'sudo -u surfmonkey surfmonkey doctor' to see what is missing" >&2
    fi
  else
    echo "surfmonkey: WARNING: the embedded browser failed verification" >&2
    printf '%s\n' "$report" | sed 's/^/surfmonkey:   /' >&2
  fi
else
  echo "surfmonkey: the embedded browser could not be unpacked now and will be unpacked on first start" >&2
  printf '%s\n' "$out" | sed 's/^/surfmonkey:   /' >&2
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
