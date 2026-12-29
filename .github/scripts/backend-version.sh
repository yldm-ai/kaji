#!/usr/bin/env bash
# Prints the version of the daemon that an app built from commit $1 carries: the newest release that the commit contains, or the version in the nsgo.yaml of the desktop app when that is above it. nsgo.yaml alone falls behind, as next-version.sh raises the version without it.
set -euo pipefail

sha=$1
number='(0|[1-9][0-9]*)'
pattern="$number\.$number\.$number\.$number"
project=apps/ade
# The desktop app was in apps/kaji before.
git cat-file -e "$sha:$project/nsgo.yaml" 2>/dev/null || project=apps/kaji
raised=$(git show "$sha:$project/nsgo.yaml" | sed -nE 's/^version: *//p')
if ! [[ "$raised" =~ ^$pattern$ ]]; then
  echo "$project/nsgo.yaml: version \"$raised\" does not have four numbers" >&2
  exit 1
fi
{ echo "$raised"; git tag --list --merged "$sha" | sed -nE "s/^v($pattern)$/\1/p"; } | sort -V | tail -1
