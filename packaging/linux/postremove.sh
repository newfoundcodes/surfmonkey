#!/bin/sh
set -e
if command -v systemctl >/dev/null 2>&1; then
  systemctl daemon-reload >/dev/null 2>&1 || true
fi
rm -rf /var/cache/surfmonkey
if [ "$1" = "purge" ]; then
  rm -rf /var/lib/surfmonkey /etc/surfmonkey /etc/apparmor.d/surfmonkey-browser
  if getent passwd surfmonkey >/dev/null 2>&1; then
    userdel surfmonkey >/dev/null 2>&1 || true
  fi
  if getent group surfmonkey >/dev/null 2>&1; then
    groupdel surfmonkey >/dev/null 2>&1 || true
  fi
fi
exit 0
