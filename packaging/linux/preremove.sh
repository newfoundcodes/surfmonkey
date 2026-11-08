#!/bin/sh
set -e
if command -v systemctl >/dev/null 2>&1; then
  if [ "$1" = "remove" ] || [ "$1" = "0" ]; then
    systemctl stop surfmonkey.service >/dev/null 2>&1 || true
    systemctl disable surfmonkey.service >/dev/null 2>&1 || true
  fi
fi
exit 0
