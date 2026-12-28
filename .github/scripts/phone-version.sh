#!/usr/bin/env bash
# Prints the version and the build number of the phone's app for commit $1 (default HEAD), such as "0.2.2 104".
#
# Both come from the desktop's release: Apple allows three numbers in a version, so MAJOR.MINOR.PATCH is the version and BUILD the build number. A small release raises only the build number and a bigger one the version, by the rules in next-version.sh. A commit that is released has the numbers of the first release with it, any other those of the next release.
set -euo pipefail

sha=${1:-HEAD}
release=$("$(dirname "${BASH_SOURCE[0]}")/next-version.sh" "$sha")
if [[ -z "$release" ]]; then
  number='(0|[1-9][0-9]*)'
  release=$(git tag --list 'v*' --contains "$sha" | sed -nE "s/^v($number\.$number\.$number\.$number)$/\1/p" | sort -V | sed -n 1p)
fi
echo "${release%.*} ${release##*.}"
