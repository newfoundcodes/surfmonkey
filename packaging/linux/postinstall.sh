#!/bin/sh
set -e
mkdir -p /var/lib/surfmonkey/downloads
chown -R surfmonkey:surfmonkey /var/lib/surfmonkey
if command -v systemctl >/dev/null 2>&1; then
  systemctl daemon-reload >/dev/null 2>&1 || true
  if [ "$1" = "configure" ] || [ "$1" = "1" ]; then
    systemctl enable surfmonkey.service >/dev/null 2>&1 || true
  fi
  if systemctl is-active --quiet surfmonkey.service; then
    systemctl restart surfmonkey.service >/dev/null 2>&1 || true
  fi
fi
if ! command -v chromium >/dev/null 2>&1 && ! command -v chromium-browser >/dev/null 2>&1 && ! command -v google-chrome >/dev/null 2>&1 && ! command -v google-chrome-stable >/dev/null 2>&1; then
  echo "surfmonkey: no Chromium based browser found. Install chromium or google-chrome-stable, or set browser.path in /etc/surfmonkey/config.yaml." >&2
fi
echo "surfmonkey installed. Start it with: sudo systemctl start surfmonkey"
exit 0
