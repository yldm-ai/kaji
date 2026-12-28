#!/usr/bin/env bash
# Gives a release that does not build the desktop app the newest desktop files, and prints the desktop versions they are of. They come from the newest full release that built the app itself, whether or not it is the latest. Made a prerelease or a draft again, it is passed over, and the next release carries the app before it. It also takes the hint for Windows out of the install script, built or copied.
#
#   carry-desktop.sh TARGETS FOLDER
#
# TARGETS are the NSGo desktop targets the release builds: macos_arm64,linux_x64,linux_arm64, or "" for none. It is all or none, because one signed list, nsgo-update.yaml, names the packages of every target, and a build writes only its own into it: the apps of the others would find no update any more. The website, install.sh and the update check of installed apps all read releases/latest/download/, so each release has to hold the installers, if only earlier ones. Only the files named here are carried: what an earlier release had for another platform, such as Windows, stays behind.
# Either way FOLDER then holds each package its nsgo-update.yaml names, with the SHA-256 given there, or the script fails.
# With CARRY_CACHE set to a folder, the files are kept there under their SHA-256, and the next release takes those that did not change from it.
set -euo pipefail
targets=$1
folder=$2
all=macos_arm64,linux_x64,linux_arm64
if [[ -n "$targets" && "$targets" != "$all" ]]; then echo "\"$targets\" are not the desktop targets of Kaji. Use $all or \"\"." >&2; exit 1; fi

# NSGo's install script sends Windows to install.ps1, which no release has. A copy carried from an earlier release says so too.
unname_windows() {
  local file="$folder/install.sh"
  [[ -f "$file" ]] || return 0
  sed 's/; on Windows run: [^"]*"/"/' "$file" > "$file.new"
  mv "$file.new" "$file"
}

sha256() { if command -v sha256sum >/dev/null; then sha256sum "$1"; else shasum -a 256 "$1"; fi | cut -d' ' -f1; }
# check fails unless the folder holds what the signed list names. An app that finds the list but not the package could not update.
check() {
  local list=nsgo-update.yaml name sum
  while read -r name sum; do
    if [[ ! -f "$folder/$name" ]]; then
      echo "::error::$list names $name, which this release would not have." >&2
      return 1
    fi
    if [[ "$(sha256 "$folder/$name")" != "$sum" ]]; then
      echo "::error::$name is not the file that $list names." >&2
      return 1
    fi
  done < <(awk '{ gsub(/"/, "") } $1 == "-" && $2 == "url:" { name = $3 } $1 == "sha256:" && name !~ /:\/\// && name != "" { print name, $2; name = "" }' "$folder/$list")
}
if [[ -n "$targets" ]]; then
  for target in ${targets//,/ }; do
    if ! grep -q "^  $target:" "$folder/nsgo-update.yaml"; then echo "::error::nsgo-update.yaml names no package for $target." >&2; exit 1; fi
  done
  check
  unname_windows
  exit
fi

# The first ones every release has had, and the script stops without them. Packages for Linux came later: check misses them when the list names them.
patterns=('kaji-[0-9]*-macos-arm64.dmg*' 'appcast-macos_arm64.xml*' 'install.sh' 'nsgo-update.yaml*')
needed=${#patterns[@]}
patterns+=('kaji-[0-9]*-linux-x64.*' 'kaji-[0-9]*-linux-arm64.*' 'appcast-linux_x64.xml*' 'appcast-linux_arm64.xml*' 'nsgo-update-notes-*.md')

mkdir -p "$folder"
# A connection to GitHub's storage sometimes slows to a crawl while a new one is fast, so curl gives up below 200 kB/s and goes on from there with a new one.
download() {
  local file="$folder/$1" try
  for try in {1..20}; do
    if curl -fsSL -C - --connect-timeout 20 --speed-limit 200000 --speed-time 20 -o "$file" "$2"; then return; fi
    echo "$1: the download stopped, try $try" >&2
    sleep 1
  done
  return 1
}
cache=${CARRY_CACHE:-}
used=' '
# fetch NAME URL SHA256
fetch() {
  local file="$folder/$1" kept="$cache/$3"
  rm -f "$file"
  if [[ -z "$cache" ]]; then download "$1" "$2"; return; fi
  if [[ ! -f "$kept" || "$(sha256 "$kept")" != "$3" ]]; then
    download "$1" "$2"
    if [[ "$(sha256 "$file")" != "$3" ]]; then echo "$1: the download is damaged" >&2; return 1; fi
    mv "$file" "$kept"
  fi
  cp "$kept" "$file"
  used+="$3 "
}
[[ -z "$cache" ]] || mkdir -p "$cache"
# A release built its app itself when the disk image has the number of the release.
# shellcheck disable=SC2016 # $version is one of jq.
built=$(gh api --paginate "repos/$GITHUB_REPOSITORY/releases?per_page=100" --jq '.[] | select((.draft or .prerelease) | not) | (.tag_name | ltrimstr("v")) as $version | select(any(.assets[]; .name == "kaji-\($version)-macos-arm64.dmg")) | $version')
if [[ -z "$built" ]]; then
  echo "::error::No release built the desktop app. Set the variable KAJI_DESKTOP_TARGETS and release again to build it." >&2
  exit 1
fi
source=v$(sort -V <<< "$built" | tail -1)
assets=$(gh api "repos/$GITHUB_REPOSITORY/releases/tags/$source" --jq '.assets[] | "\(.name) \(.browser_download_url) \(.digest // "" | ltrimstr("sha256:"))"')
while read -r name url sum; do
  for pattern in "${patterns[@]}"; do
    # shellcheck disable=SC2053 # The pattern is one.
    if [[ "$name" == $pattern ]]; then fetch "$name" "$url" "$sum"; break; fi
  done
done <<< "$assets"
if [[ -n "$cache" ]]; then
  for kept in "$cache"/*; do [[ "$used" == *" ${kept##*/} "* ]] || rm -f "$kept"; done
fi

unname_windows

# A missing file would break downloads and updates for everybody, so the release stops here.
for pattern in "${patterns[@]:0:needed}"; do
  if ! compgen -G "$folder/$pattern" >/dev/null; then
    echo "::error::The release $source has no $pattern to carry over. Set the variable KAJI_DESKTOP_TARGETS and release again to build it." >&2
    exit 1
  fi
done
for file in "$folder"/kaji-[0-9]*-macos-arm64.dmg; do
  name=${file##*/kaji-}
  echo "macOS ${name%-macos-arm64.dmg}"
done
for file in "$folder"/kaji-[0-9]*-linux-x64.AppImage; do
  [[ -f "$file" ]] || continue
  name=${file##*/kaji-}
  echo "Linux ${name%-linux-x64.AppImage}"
done
check
