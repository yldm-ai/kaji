#!/usr/bin/env bash
set -euo pipefail
script=$(cd "$(dirname "$0")" && pwd)/attach-desktop.sh
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
mkdir -p "$dir/bin" "$dir/releases"
export GITHUB_REPOSITORY=yldm-ai/kaji ATTACH_PAUSE=0 STATE="$dir/releases" LOG="$dir/log" PATH="$dir/bin:$PATH"

# Stands in for gh, with a folder of files for each release: $STATE/<tag>/<name>. The ID of an asset is <tag>:<name>. The request whose number is in $STATE/../fail fails.
cat > "$dir/bin/gh" <<'GH'
#!/usr/bin/env bash
set -euo pipefail
echo "$*" >> "$LOG"
if [[ -f "$LOG.fail" ]] && grep -qE -- "$(cat "$LOG.fail")" <<< "$*"; then rm "$LOG.fail"; exit 1; fi
last() { ls "$STATE" | sort -V | tail -1; }
if [[ "$1 $2" == 'release upload' ]]; then
  tag=$3
  shift 6
  for file; do cp -L "$file" "$STATE/$tag/"; done
  exit
fi
method=GET
args=()
while (( $# )); do case "$1" in --method) method=$2; shift 2 ;; --paginate | --silent) shift ;; *) args+=("$1"); shift ;; esac; done
path=${args[1]#repos/yldm-ai/kaji/releases}
case "$method $path" in
  'GET /latest') last ;;
  'GET ?per_page=100') for tag in $(ls "$STATE"); do if [[ -f "$STATE/$tag/kaji-${tag#v}-macos-arm64.dmg" ]]; then echo "${tag#v}"; fi; done ;;
  'GET /tags/'*)
    tag=${path#/tags/}
    case "${args[3]}" in
      .assets*) for file in "$STATE/$tag"/*; do echo "$tag:${file##*/} ${file##*/}"; done ;;
      .body*) cat "$LOG.$tag.body" 2>/dev/null || true ;;
      .id) echo "id-$tag" ;;
    esac ;;
  'DELETE /assets/'*) id=${path#/assets/}; rm "$STATE/${id%%:*}/${id#*:}" ;;
  'PATCH /assets/'*)
    id=${path#/assets/}; to="$STATE/${id%%:*}/${args[3]#name=}"
    # GitHub refuses a name that is taken.
    [[ ! -e "$to" ]] || exit 1
    mv "$STATE/${id%%:*}/${id#*:}" "$to"
    # Whoever reads the list at any moment finds the packages it names.
    for list in "$STATE"/*/nsgo-update.yaml; do while read -r name; do [[ -f "${list%/*}/$name" ]] || echo "$list names $name" >> "$LOG.broken"; done < "$list"; done ;;
  'PATCH /id-'*) printf '%s' "${args[3]#body=}" > "$LOG.${path#/id-}.body" ;;
  *) echo "unexpected: $method $path" >&2; exit 2 ;;
esac
GH
chmod +x "$dir/bin/gh"

# app FOLDER VERSION: the files of a desktop build.
app() {
  mkdir -p "$1"
  local name
  for name in "kaji-$2-macos-arm64.dmg" "kaji-$2-macos-arm64.dmg.sha256" "kaji-$2-linux-x64.deb" "kaji-$2-linux-arm64.AppImage" appcast-macos_arm64.xml install.sh nsgo-update.yaml.sha256; do echo "$2" > "$1/$name"; done
  printf '%s\n' "kaji-$2-macos-arm64.dmg" "kaji-$2-linux-x64.deb" "kaji-$2-linux-arm64.AppImage" > "$1/nsgo-update.yaml"
}
reset() {
  rm -rf "$STATE" "$LOG"*
  for tag in v0.2.0.9 v0.2.0.10 v0.2.0.11; do
    app "$STATE/$tag" 0.2.0.9
    echo daemon > "$STATE/$tag/kaji-cli-darwin-arm64"
    echo daemon > "$STATE/$tag/kaji-backend.yaml"
  done
  printf 'Built. These desktop installers are of an earlier version, as this release did not build them: macOS 0.2.0.9, Linux 0.2.0.9.\n\n## News' > "$LOG.v0.2.0.10.body"
}
# has TAG VERSION: the release has exactly this app and its own commands.
has() {
  rm -rf "$dir/want"
  app "$dir/want" "$2"
  echo daemon > "$dir/want/kaji-cli-darwin-arm64"
  echo daemon > "$dir/want/kaji-backend.yaml"
  diff -r "$dir/want" "$STATE/$1" || { echo "$1 does not have the app $2" >&2; exit 1; }
  if [[ -s "$LOG.broken" ]]; then cat "$LOG.broken" >&2; exit 1; fi
}
app "$dir/new" 0.2.0.10
# Not part of the app, so it stays here.
echo x > "$dir/new/install.ps1"

reset
[[ -z "$("$script" --behind)" ]]
"$script" "$dir/new" v0.2.0.10 v0.2.0.11 >/dev/null
has v0.2.0.10 0.2.0.10
has v0.2.0.11 0.2.0.10
has v0.2.0.9 0.2.0.9
[[ "$(cat "$LOG.v0.2.0.10.body")" == $'Built. The desktop installers are of version 0.2.0.10.\n\n## News' ]]

# Again, nothing is sent.
rm "$LOG"
"$script" "$dir/new" v0.2.0.10 >/dev/null
if grep -qE 'upload|DELETE|PATCH' "$LOG"; then echo 'the same app went up twice' >&2; exit 1; fi
# An older app never takes the place of a newer one.
app "$dir/old" 0.2.0.8
"$script" "$dir/old" v0.2.0.10 >/dev/null
has v0.2.0.10 0.2.0.10

# A release that came out meanwhile carries the older app and is found.
app "$STATE/v0.2.0.12" 0.2.0.9
[[ "$("$script" --behind)" == v0.2.0.12 ]]

# A request that fails once is repeated, wherever it is.
for fail in upload 'DELETE.*update.yaml ' 'PATCH.*dmg' 'PATCH.*yaml'; do
  reset
  echo "$fail" > "$LOG.fail"
  "$script" "$dir/new" v0.2.0.10 >/dev/null 2>&1
  [[ ! -f "$LOG.fail" ]] || { echo "nothing matched $fail" >&2; exit 1; }
  has v0.2.0.10 0.2.0.10
done

# A run that broke off half way is finished by the next.
reset
cp "$dir/new/kaji-0.2.0.10-macos-arm64.dmg" "$STATE/v0.2.0.10/"
echo part > "$STATE/v0.2.0.10/waiting-nsgo-update.yaml"
"$script" "$dir/new" v0.2.0.10 >/dev/null
has v0.2.0.10 0.2.0.10

mkdir "$dir/empty"
if "$script" "$dir/empty" v0.2.0.10 >/dev/null 2>&1; then echo 'a folder without an app was accepted' >&2; exit 1; fi
echo ok
