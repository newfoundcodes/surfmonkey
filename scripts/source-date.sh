#!/usr/bin/env bash
# Prints the date that a build stamps into the binary (internal/version.Date) as RFC 3339 in UTC.
#
# It is the time of the commit that is built and not the time of the build, so that building one commit twice gives the same
# binary. In this order:
#
#   1. SOURCE_DATE_EPOCH, when it is set: seconds since the epoch, the convention of reproducible builds (https://reproducible-builds.org/specs/source-date-epoch/).
#   2. The committer time of HEAD, when this is a git checkout with a commit.
#   3. The time of the build. This is the one case in which two builds of the same source differ: a tarball of the source without
#      .git and without the variable.
set -euo pipefail

epoch="${SOURCE_DATE_EPOCH:-}"
if [ -z "$epoch" ]; then
  epoch="$(git log -1 --format=%ct 2>/dev/null || true)"
elif [[ ! "$epoch" =~ ^[0-9]+$ ]]; then
  echo "source-date.sh: SOURCE_DATE_EPOCH is \"$epoch\", which is not a number of seconds" >&2
  exit 1
fi

if [[ ! "$epoch" =~ ^[0-9]+$ ]]; then
  date -u +%Y-%m-%dT%H:%M:%SZ
  exit 0
fi
# The date of macOS and the BSDs reads a number that starts with 0 as octal.
epoch=$((10#$epoch))
# GNU date takes -d @SECONDS, the date of macOS and the BSDs takes -r SECONDS.
date -u -d "@${epoch}" +%Y-%m-%dT%H:%M:%SZ 2>/dev/null || date -u -r "${epoch}" +%Y-%m-%dT%H:%M:%SZ
