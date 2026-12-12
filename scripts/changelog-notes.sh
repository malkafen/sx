#!/bin/sh
# Prints the body of the "## [VERSION]" section of CHANGELOG.md (VERSION without
# the leading v); fails when the section is missing or empty.
# usage: scripts/changelog-notes.sh VERSION [CHANGELOG]
set -eu
[ $# -ge 1 ] && [ $# -le 2 ] || { echo "usage: $0 VERSION [CHANGELOG]" >&2; exit 2; }
version=$1
file=${2:-CHANGELOG.md}

notes=$(awk -v h="## [$version]" '
  index($0, h) == 1 { on = 1; next }
  on && /^## / { exit }
  on && /^\[[^]]*\]: / { next }
  on { print }
' "$file" | sed -e '/./,$!d')
[ -n "$notes" ] || { echo "$0: no notes for $version in $file" >&2; exit 1; }
printf '%s\n' "$notes"
