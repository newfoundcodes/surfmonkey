#!/bin/sh
set -e
if ! getent group surfmonkey >/dev/null 2>&1; then
  groupadd --system surfmonkey
fi
if ! getent passwd surfmonkey >/dev/null 2>&1; then
  useradd --system --gid surfmonkey --home-dir /var/lib/surfmonkey --no-create-home --shell /usr/sbin/nologin --comment "Surfmonkey service" surfmonkey
fi
exit 0
