#!/usr/bin/env bash
# Prints what a build of the phone's app for commit $1 (default HEAD) is numbered: its version, its build number and the desktop release it goes with, such as "0.2.3 1950 0.2.2.113".
#
# The version is that of apps/companion/nsgo.yaml, raised there by hand for a big release. The build number is the number of commits, so it rises with every release by itself. Apple takes no build number twice, or one below the last, for a version.
set -euo pipefail

sha=${1:-HEAD}
# Builds up to this one are in TestFlight or reserved.
read -r taken _ < <(git show "$sha:apps/companion/acceptance/last-build")
version=$(git show "$sha:apps/companion/nsgo.yaml" | sed -nE 's/^version: *//p')
number='(0|[1-9][0-9]*)'
if ! [[ "$version" =~ ^$number\.$number\.$number$ ]]; then
  echo "apps/companion/nsgo.yaml: version \"$version\" does not have three numbers" >&2
  exit 1
fi
build=$(git rev-list --count "$sha")
if (( build <= taken )); then
  echo "build $build is not above $taken, the last one that is taken: build a newer commit, with its whole history" >&2
  exit 1
fi
desktop=$(git tag --list 'v*' --merged "$sha" | sed -nE "s/^v($number\.$number\.$number\.$number)$/\1/p" | sort -V | tail -1)
if [[ -z "$desktop" ]]; then
  echo "no release tag of the desktop: fetch the tags" >&2
  exit 1
fi
echo "$version $build $desktop"
