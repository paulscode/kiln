#!/bin/sh
# Prints Kiln's version. startos/versions/current.ts is the only place it is written;
# the Makefile, the Dockerfile and the release folder name all come from here.
#
#   version.sh            0.1.0:0    the StartOS package version (upstream:revision)
#   version.sh upstream   0.1.0      what `kilnd version` prints and the dashboard shows
#   version.sh dir        0.1.0.0    the builds/<dir>/ folder name
#
# Exits 1 with nothing on stdout when the version cannot be read, so callers that go on
# to `rm -rf builds/<dir>` never see an empty or half-parsed value.
set -eu

file="${KILN_VERSION_FILE:-$(dirname "$0")/../startos/versions/current.ts}"

version="$(sed -n "s/^  version: '\([0-9][0-9.]*\):\([0-9][0-9]*\)',\$/\1:\2/p" "$file" 2>/dev/null | head -n 1)"

if ! printf '%s' "$version" | grep -Eqx '[0-9]+(\.[0-9]+)+:[0-9]+'; then
  echo "version.sh: could not read the version from $file" >&2
  exit 1
fi

case "${1:-}" in
  '') printf '%s\n' "$version" ;;
  upstream) printf '%s\n' "${version%%:*}" ;;
  dir) printf '%s.%s\n' "${version%%:*}" "${version##*:}" ;;
  *)
    echo "usage: version.sh [upstream|dir]" >&2
    exit 2
    ;;
esac
