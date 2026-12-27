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

mac=(kaji-0.1.1.20-macos-arm64.dmg kaji-0.1.1.20-macos-arm64.dmg.sha256 appcast-macos_arm64.xml appcast-macos_arm64.xml.sha256 install.sh)
windows=(kaji-0.1.1.20-windows-x64-setup.exe kaji-0.1.1.20-windows-x64-setup.exe.sha256 appcast-windows_x64.xml appcast-windows_x64.xml.sha256 install.ps1 kaji-cli-windows-amd64.exe)
list=(nsgo-update.yaml nsgo-update.yaml.sha256)
for file in "${mac[@]}" "${windows[@]}" "${list[@]}" kaji-studio-0.1.0.100-macos-arm64.dmg kaji-backend.yaml kaji-cli-darwin-arm64 kaji-cli-linux-amd64; do echo old > "$LATEST/$file"; done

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
# The latest release still has files for Windows, which are left behind.
expect 'nothing built' '' 'macOS 0.1.1.20' "${mac[@]}" "${list[@]}"
expect 'macOS built' macos_arm64 ''
if "$script" windows_x64 "$dir/unknown" >/dev/null 2>&1; then
  echo 'a target Kaji does not have was accepted' >&2
  exit 1
fi

# With a cache, files that did not change are not downloaded again, those that did are, and old ones go.
export CARRY_CACHE="$dir/cache"
# Each file has contents of its own, since the cache keeps equal ones once.
for file in "$LATEST"/*; do echo "$file" > "$file"; done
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
mkdir "$dir/built"
cp "$LATEST/install.sh" "$dir/built/install.sh"
"$script" '' "$dir/named" >/dev/null
"$script" macos_arm64 "$dir/built" >/dev/null
for file in "$dir/named/install.sh" "$dir/built/install.sh"; do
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
