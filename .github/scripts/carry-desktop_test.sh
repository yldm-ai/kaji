#!/usr/bin/env bash
set -euo pipefail
script=$(cd "$(dirname "$0")" && pwd)/carry-desktop.sh
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
mkdir "$dir/bin" "$dir/latest"
export GITHUB_REPOSITORY=yldm-ai/kaji LATEST="$dir/latest" PATH="$dir/bin:$PATH"

# Stands in for "gh api", with the latest release in $LATEST.
cat > "$dir/bin/gh" <<'GH'
#!/usr/bin/env bash
set -euo pipefail
[[ "$1 $2" == 'api repos/yldm-ai/kaji/releases/latest' ]]
sha256() { if command -v sha256sum >/dev/null; then sha256sum "$1"; else shasum -a 256 "$1"; fi | cut -d' ' -f1; }
for file in "$LATEST"/*; do echo "${file##*/} file://${SOURCE:-$LATEST}/${file##*/} $(sha256 "$file")"; done
GH
chmod +x "$dir/bin/gh"

sha256() { if command -v sha256sum >/dev/null; then sha256sum "$1"; else shasum -a 256 "$1"; fi | cut -d' ' -f1; }
# list FOLDER TARGET=FILE...: writes the signed list of the packages in FOLDER, as NSGo does.
list() {
  local folder=$1 entry
  shift
  {
    printf 'format: 1\nname: Kaji\napp: dev.yldm.kaji\nversion: "0.1.1.20"\ntargets:\n'
    for entry; do printf '  %s:\n    - url: %s\n      size: 4\n      sha256: "%s"\n      kind: deb\n' "${entry%%=*}" "${entry#*=}" "$(sha256 "$folder/${entry#*=}")"; done
    printf 'signatures:\n  - algorithm: ed25519\n    signature: "x"\n'
  } > "$folder/nsgo-update.yaml"
}

mac=(kaji-0.1.1.20-macos-arm64.dmg kaji-0.1.1.20-macos-arm64.dmg.sha256 appcast-macos_arm64.xml appcast-macos_arm64.xml.sha256 install.sh)
linux=()
for arch in x64 arm64; do
  linux+=("appcast-linux_$arch.xml" "appcast-linux_$arch.xml.sha256" "kaji-0.1.1.20-linux-$arch.AppImage.zsync")
  for kind in deb AppImage; do linux+=("kaji-0.1.1.20-linux-$arch.$kind" "kaji-0.1.1.20-linux-$arch.$kind.sha256"); done
done
packages=(macos_arm64=kaji-0.1.1.20-macos-arm64.dmg linux_x64=kaji-0.1.1.20-linux-x64.deb linux_x64=kaji-0.1.1.20-linux-x64.AppImage linux_arm64=kaji-0.1.1.20-linux-arm64.deb linux_arm64=kaji-0.1.1.20-linux-arm64.AppImage)
windows=(kaji-0.1.1.20-windows-x64-setup.exe kaji-0.1.1.20-windows-x64-setup.exe.sha256 appcast-windows_x64.xml appcast-windows_x64.xml.sha256 install.ps1 kaji-cli-windows-amd64.exe)
lists=(nsgo-update.yaml nsgo-update.yaml.sha256)
for file in "${mac[@]}" "${windows[@]}" "${lists[@]}" kaji-studio-0.1.0.100-macos-arm64.dmg kaji-backend.yaml kaji-cli-darwin-arm64 kaji-cli-linux-amd64; do echo old > "$LATEST/$file"; done

# expect NAME TARGETS OUTPUT FILE...: with a list built now, the folder gets exactly these files.
expect() {
  local name=$1 targets=$2 output=$3 folder="$dir/releases" got
  shift 3
  rm -rf "$folder"
  got=$("$script" "$targets" "$folder")
  [[ "$got" == "$output" ]] || { echo "$name: printed \"$got\", want \"$output\"" >&2; exit 1; }
  got=$(if [[ -d "$folder" ]]; then ls "$folder"; fi | LC_ALL=C sort)
  [[ "$got" == "$(if (( $# )); then printf '%s\n' "$@"; fi | LC_ALL=C sort)" ]] || { echo "$name: carried $got" >&2; exit 1; }
}
# refuse NAME TARGETS FOLDER TEXT: the script stops and says why.
refuse() {
  local got
  if got=$("$script" "$2" "$3" 2>&1 >/dev/null); then echo "$1: accepted" >&2; exit 1; fi
  [[ "$got" == *"$4"* ]] || { echo "$1: said \"$got\", want \"$4\"" >&2; exit 1; }
}
# web FOLDER: adds the web app and its signed list to FOLDER.
web=(kaji-web-0.1.1.20.zip kaji-web.yaml)
web() {
  echo app > "$1/${web[0]}"
  printf 'format: 1\napp: dev.yldm.kaji.web.p2\nversion: "0.1.1.20"\ntargets:\n  linux_x64:\n    - url: %s\n      size: 4\n      sha256: "%s"\n      kind: binary\nsignatures:\n  - algorithm: ed25519\n    signature: "x"\n' "${web[0]}" "$(sha256 "$1/${web[0]}")" > "$1/kaji-web.yaml"
}
all=macos_arm64,linux_x64,linux_arm64
# The latest release still has files for Windows, which are left behind, and as the one before the first with Linux has none for it.
list "$LATEST" "${packages[0]}"
expect 'nothing built, no Linux yet' '' 'macOS 0.1.1.20' "${mac[@]}" "${lists[@]}"
for file in "${linux[@]}"; do echo old > "$LATEST/$file"; done
list "$LATEST" "${packages[@]}"
expect 'nothing built' '' $'macOS 0.1.1.20\nLinux 0.1.1.20' "${mac[@]}" "${linux[@]}" "${lists[@]}"
web "$LATEST"
expect 'nothing built, with a web app' '' $'macOS 0.1.1.20\nLinux 0.1.1.20' "${mac[@]}" "${linux[@]}" "${lists[@]}" "${web[@]}"
for targets in macos_arm64 linux_x64,linux_arm64 windows_x64; do refuse "built $targets" "$targets" "$dir/some" 'are not the desktop targets'; done

# The apps would find an update they cannot download, on whichever way the file is missing.
mv "$LATEST/kaji-0.1.1.20-linux-arm64.AppImage" "$dir/"
refuse 'a package is missing' '' "$dir/missing" 'names kaji-0.1.1.20-linux-arm64.AppImage'
echo other > "$LATEST/kaji-0.1.1.20-linux-arm64.AppImage"
refuse 'a package is another one' '' "$dir/other" 'kaji-0.1.1.20-linux-arm64.AppImage is not the file'
mv "$dir/kaji-0.1.1.20-linux-arm64.AppImage" "$LATEST/"
mv "$LATEST/${web[0]}" "$dir/"
refuse 'the web app is missing' '' "$dir/no-web" "kaji-web.yaml names ${web[0]}"
echo other > "$LATEST/${web[0]}"
refuse 'the web app is another one' '' "$dir/other-web" "${web[0]} is not the file that kaji-web.yaml names"
mv "$dir/${web[0]}" "$LATEST/"

# A release that builds the app has nothing to carry, and its own list is checked the same way.
cp -R "$LATEST" "$dir/built"
[[ -z "$("$script" "$all" "$dir/built")" ]]
mv "$dir/built/kaji-web.yaml" "$dir/"
refuse 'the web app was not built' "$all" "$dir/built" 'not the web app'
mv "$dir/kaji-web.yaml" "$dir/built/"
rm "$dir/built/kaji-0.1.1.20-linux-x64.deb"
refuse 'a built package is missing' "$all" "$dir/built" 'names kaji-0.1.1.20-linux-x64.deb'
list "$dir/built" "${packages[0]}"
refuse 'built for macOS alone' "$all" "$dir/built" 'names no package for linux_x64'

# With a cache, files that did not change are not downloaded again, those that did are, and old ones go.
export CARRY_CACHE="$dir/cache"
# Each file has contents of its own, since the cache keeps equal ones once.
for file in "$LATEST"/*; do echo "$file" > "$file"; done
list "$LATEST" "${packages[@]}"
web "$LATEST"
"$script" '' "$dir/first" >/dev/null
count=$(ls "$CARRY_CACHE" | wc -l)
SOURCE=/nowhere "$script" '' "$dir/second" >/dev/null
diff -r "$dir/first" "$dir/second"
echo changed > "$LATEST/install.sh"
"$script" '' "$dir/third" >/dev/null
[[ "$(cat "$dir/third/install.sh")" == changed && "$(ls "$CARRY_CACHE" | wc -l)" == "$count" ]]
for file in "$CARRY_CACHE"/*; do echo damaged > "$file"; done
"$script" '' "$dir/fourth" >/dev/null
diff -r "$dir/third" "$dir/fourth"
unset CARRY_CACHE

# The install script names no Windows, whether it is carried or was just built.
cat > "$LATEST/install.sh" <<'SH'
#!/bin/sh
case "$(uname -s)" in
  Darwin) ;;
  *)
    fail "no package for $(uname -s); on Windows run: irm https://github.com/$repository/releases/latest/download/install.ps1 | iex"
    ;;
esac
SH
cp -R "$LATEST" "$dir/new"
"$script" '' "$dir/named" >/dev/null
"$script" "$all" "$dir/new" >/dev/null
for file in "$dir/named/install.sh" "$dir/new/install.sh"; do
  sh -n "$file"
  if grep -iE 'windows|\.ps1' "$file" >&2 || ! grep -qF 'fail "no package for $(uname -s)"' "$file"; then
    echo "$file still names Windows" >&2
    exit 1
  fi
done

rm "$LATEST/install.sh"
if "$script" '' "$dir/incomplete" >/dev/null 2>&1; then
  echo 'a latest release without install.sh was accepted' >&2
  exit 1
fi
echo ok
