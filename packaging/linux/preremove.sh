#!/bin/sh
set -e
if command -v systemctl >/dev/null 2>&1; then
  if [ "$1" = "remove" ] || [ "$1" = "0" ]; then
    systemctl stop surfmonkey.service >/dev/null 2>&1 || true
    systemctl disable surfmonkey.service >/dev/null 2>&1 || true
  fi
fi
if [ -f /etc/apparmor.d/surfmonkey-browser ] && command -v apparmor_parser >/dev/null 2>&1 && [ -d /sys/kernel/security/apparmor ]; then
  apparmor_parser -R /etc/apparmor.d/surfmonkey-browser >/dev/null 2>&1 || true
fi
exit 0
