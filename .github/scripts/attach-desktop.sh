#!/usr/bin/env bash
# Puts the files of a newly built desktop app into releases that are out already, in place of the older app they carry. release-desktop.sh and .github/workflows/desktop-update.yml build the app after the daemon's release, because nobody waits for it there.
#
#   attach-desktop.sh --behind         prints the latest release when an earlier one built a newer app than it has
#   attach-desktop.sh FOLDER TAG...    puts the desktop files in FOLDER into these releases
#
# FOLDER is what carry-desktop.sh accepts. The files go up under another name first, which takes minutes, and get their own within seconds: installed apps read nsgo-update.yaml of the latest release at any time, and carry-desktop.sh copies the files of a release that built its app. A release that has this app or a newer one stays as it is, so a second run is harmless.
set -euo pipefail
repo=repos/$GITHUB_REPOSITORY
# Leftovers with this name are of a run that broke off, and nothing carries them.
waiting=waiting-
pause=${ATTACH_PAUSE:-20}

# again COMMAND...: GitHub refuses or breaks off an upload now and then.
again() {
  local try
  for try in 1 2 3 4; do
    if "$@"; then return; fi
    if (( try == 4 )); then return 1; fi
    echo "Try $try failed: ${*:1:3}" >&2
    sleep $(( pause * try * try ))
  done
}
# versions reads names of files and prints the versions of the Mac apps among them, the newest last.
versions() { sed -nE 's/^kaji-([0-9][0-9.]*)-macos-arm64\.dmg$/\1/p' | sort -V; }
# assets TAG: the names of the files of a release after their IDs.
assets() { gh api "$repo/releases/tags/$1" --jq '.assets[] | "\(.id) \(.name)"'; }
newer() { [[ "$1" != "$2" && "$(printf '%s\n%s\n' "$1" "$2" | sort -V | tail -1)" == "$1" ]]; }

if [[ "$1" == --behind ]]; then
  latest=$(gh api "$repo/releases/latest" --jq .tag_name)
  has=$(assets "$latest" | cut -d' ' -f2 | versions | tail -1)
  # As carry-desktop.sh finds them.
  # shellcheck disable=SC2016 # $version is one of jq.
  built=$(gh api --paginate "$repo/releases?per_page=100" --jq '.[] | select((.draft or .prerelease) | not) | (.tag_name | ltrimstr("v")) as $version | select(any(.assets[]; .name == "kaji-\($version)-macos-arm64.dmg")) | $version' | sort -V | tail -1)
  # A release older than the app it would get stays with what it has.
  if [[ -n "$built" ]] && newer "$built" "${has:-0}" && ! newer "$built" "${latest#v}"; then echo "$latest"; fi
  exit
fi

folder=$1
shift
version=$(cd "$folder" && printf '%s\n' kaji-*-macos-arm64.dmg | versions | tail -1)
if [[ -z "$version" ]]; then echo "::error::$folder has no app for macOS." >&2; exit 1; fi
stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
# The packages come first and the signed list last, because an app that reads the list asks for a package next. The disk image is what says that a release built its app, so it comes when the other packages are there.
names=()
for pattern in 'kaji-[0-9]*-linux-*' 'nsgo-update-notes-*.md' 'kaji-[0-9]*-macos-arm64.dmg*' 'install.sh' 'appcast-*' 'nsgo-update.yaml.sha256' 'nsgo-update.yaml'; do
  # shellcheck disable=SC2231 # The pattern is one.
  for file in "$folder"/$pattern; do
    [[ -f "$file" ]] || continue
    names+=("${file##*/}")
    ln -s "$(cd "$folder" && pwd)/${file##*/}" "$stage/$waiting${file##*/}"
  done
done
[[ -f "$folder/nsgo-update.yaml" ]] || { echo "::error::$folder has no nsgo-update.yaml." >&2; exit 1; }

# A repeated request finds nothing when only the answer to the first was lost.
delete() {
  local said
  if said=$(gh api --method DELETE "$repo/releases/assets/$1" --silent 2>&1) || [[ "$said" == *'HTTP 404'* ]]; then return; fi
  echo "$said" >&2
  return 1
}
rename() { gh api --method PATCH "$repo/releases/assets/$1" -f "name=$2" --silent; }

for tag; do
  before=$(again assets "$tag")
  has=$(cut -d' ' -f2 <<< "$before" | versions | tail -1)
  left=$(awk -v waiting="$waiting" 'index($2, waiting) == 1' <<< "$before")
  if [[ -n "$has" ]] && ! newer "$version" "$has" && [[ -z "$left" ]]; then
    echo "$tag has the app $has."
    continue
  fi
  if [[ -n "$has" ]] && newer "$has" "$version"; then
    echo "$tag has the newer app $has."
    continue
  fi
  again gh release upload "$tag" --repo "$GITHUB_REPOSITORY" --clobber "$stage/$waiting"*
  now=$(again assets "$tag")
  id() { awk -v name="$1" '$2 == name { print $1 }' <<< "$now"; }
  for name in "${names[@]}"; do
    new=$(id "$waiting$name")
    if [[ -z "$new" ]]; then echo "::error::$tag did not get $name." >&2; exit 1; fi
    old=$(id "$name")
    [[ -z "$old" ]] || again delete "$old"
    again rename "$new" "$name"
  done
  # What the list named before, and what a broken run left.
  while read -r old name; do
    case "$name" in
      "$waiting"*) ;;
      kaji-[0-9]*-macos-* | kaji-[0-9]*-linux-* | nsgo-update-notes-*.md) ;;
      *) continue ;;
    esac
    for kept in "${names[@]}"; do [[ "$name" != "$kept" && "$name" != "$waiting$kept" ]] || continue 2; done
    again delete "$old"
  done <<< "$now"
  # The release said that its installers are of an earlier version.
  note='These desktop installers are of an earlier version, as this release did not build them: [^
]*\.'
  body=$(again gh api "$repo/releases/tags/$tag" --jq '.body // ""')
  said="The desktop installers are of version $version."
  if [[ "$body" =~ $note ]]; then
    body=${body/"${BASH_REMATCH[0]}"/"$said"}
    id=$(again gh api "$repo/releases/tags/$tag" --jq .id)
    again gh api --method PATCH "$repo/releases/$id" -f "body=$body" --silent
  fi
  echo "$tag got the app $version."
done
