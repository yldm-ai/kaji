#!/usr/bin/env bash
# Prints the version to release commit $1 as, or nothing when a release already contains it.
#
# The version rises from the newest release by itself:
#
# - MINOR for a breaking change, which has "!" after the type in its title or a BREAKING CHANGE line, and for a new feature (feat) 7 days after MINOR last rose.
# - PATCH for a new feature a day after PATCH last rose.
# - BUILD for everything else. It counts from 100: GitHub lists the releases of a day by their tags as text, where v0.2.0.9 comes above v0.2.0.10, and numbers of three digits sort the same as text.
#
# A version in the nsgo.yaml of the desktop app above the newest release is taken instead. MAJOR rises only that way.
set -euo pipefail

sha=$1
project=apps/ade
# The desktop app was in apps/kaji before.
git cat-file -e "$sha:$project/nsgo.yaml" 2>/dev/null || project=apps/kaji
prefix=v
case ${2:-} in
  ''|ade) ;;
  studio|coordinator|flow|arena|automation|canvas|chat|inbox|ops|pilot|review)
    project="apps/$2"
    prefix="$2-v"
    ;;
  *) echo "Unknown desktop client: $2" >&2; exit 1 ;;
esac
number='(0|[1-9][0-9]*)'
pattern="$number\.$number\.$number\.$number"
raised=$(git show "$sha:$project/nsgo.yaml" | sed -nE 's/^version: *//p')
if ! [[ "$raised" =~ ^$pattern$ ]]; then
  echo "$project/nsgo.yaml: version \"$raised\" does not have four numbers" >&2
  exit 1
fi

# releases lists the released versions, oldest first, that the given git tag options select.
releases() {
  git tag --list "$@" | sed -nE "s/^${prefix}($pattern)$/\1/p" | sort -V
}
newer() {
  [[ "$1" != "$2" && "$(printf '%s\n%s\n' "$1" "$2" | sort -V | tail -1)" == "$1" ]]
}
# days prints how many days before the commit the first release of the versions that start with $1 was committed.
days() {
  local first
  first=$(releases "${prefix}$1.*" | sed -n 1p)
  echo $((($(git log -1 --format=%ct "$sha") - $(git log -1 --format=%ct "$prefix$first")) / 86400))
}
min_protocol() {
  { git show "$1:packages/protocol/version.go" 2>/dev/null || true; } | sed -nE 's/^[[:space:]]*MinProtocolVersion = ([0-9]+)$/\1/p'
}

if [[ -n "$(releases --contains "$sha")" ]]; then
  exit 0
fi
newest=$(releases | tail -1)
if [[ -z "$newest" ]] || { newer "$raised" "$newest" && [[ "${raised%.*}" != "${newest%.*}" ]]; }; then
  version=$raised
else
  # Apps install a release by themselves, so one must not shut out the apps, tools and daemons that work with the release before it unless somebody decided that.
  before=$(min_protocol "$prefix$newest")
  now=$(min_protocol "$sha")
  if (( ${now:-1} > ${before:-1} )); then
    echo "MinProtocolVersion went from ${before:-1} to $now since $newest: raise MAJOR.MINOR.PATCH in $project/nsgo.yaml for a release that older apps cannot connect to" >&2
    exit 1
  fi
  IFS=. read -r major minor patch build <<< "$newest"
  titles=$(git log --no-merges --format=%s "$prefix$newest..$sha")
  texts=$(git log --no-merges --format=%b "$prefix$newest..$sha")
  feature=
  if grep -qE '^feat(\([^)]*\))?!?:' <<< "$titles"; then feature=1; fi
  if grep -qE '^[a-z]+(\([^)]*\))?!:' <<< "$titles" || grep -qE '^BREAKING[ -]CHANGE:' <<< "$texts" || [[ -n "$feature" && $(days "$major.$minor") -ge 7 ]]; then
    version=$major.$((minor + 1)).0.100
  elif [[ -n "$feature" && $(days "$major.$minor.$patch") -ge 1 ]]; then
    version=$major.$minor.$((patch + 1)).100
  else
    version=$major.$minor.$patch.$((build + 1))
  fi
fi
if (( ${version##*.} < 100 )); then version=${version%.*}.100; fi
echo "$version"
