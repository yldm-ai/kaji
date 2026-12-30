#!/usr/bin/env bash
# Builds the desktop app for a release of the daemon that is out, on this Mac and without GitHub's runners, and puts it into that release and into the latest one, where installed apps find it within an hour. See .agents/notes/implemented/feature/2026-12-30-the-desktop-app-follows-the-daemon.md.
#
#   release-desktop.sh TAG
#
# The app is built from a checkout of TAG of its own, so changes and branches here do not matter. It is uploaded only when the tests of the clients passed for the commit, here or on GitHub, and its signature and notarization are right.
#
# The keychain of this Mac holds the Developer ID certificate and, as dev.yldm.kaji.nsgo-updates, the key that signs updates. The environment gives the rest:
#
#   NSGO_NOTARY_KEY, NSGO_NOTARY_KEY_ID, NSGO_NOTARY_ISSUER   the App Store Connect key that notarizes: its file, its ID and its issuer
#   SENTRY_DSN   where crash reports go, or "" for a build that reports none
#   WORK         a folder with 15 GB of room, by default a temporary one
#   TEST_ON      a command that runs its arguments on another computer in the same folder, such as rbuild: the tests wait in real time, which a Mac that builds exceeds
set -euo pipefail
tag=$1
if [[ ! "$tag" =~ ^v(0|[1-9][0-9]*)(\.(0|[1-9][0-9]*)){3}$ ]]; then echo "\"$tag\" is no release of the daemon." >&2; exit 2; fi
version=${tag#v}
: "${NSGO_NOTARY_KEY:?}" "${NSGO_NOTARY_KEY_ID:?}" "${NSGO_NOTARY_ISSUER:?}" "${SENTRY_DSN?Set it to nothing for a build without crash reports}"
export GITHUB_REPOSITORY=yldm-ai/kaji
# The updater installs a Mac update only when the team that signed the running app signed it too.
team=LXCL4Z68GU
# All or none, see carry-desktop.sh.
targets=macos_arm64,linux_x64,linux_arm64
here=$(cd "$(dirname "$0")" && pwd)

if [[ "$(gh api "repos/$GITHUB_REPOSITORY/releases/tags/$tag" --jq '.draft or .prerelease')" != false ]]; then echo "$tag is not released." >&2; exit 1; fi
files=$(gh api "repos/$GITHUB_REPOSITORY/releases/tags/$tag" --jq '.assets[].name')
if grep -qxF "kaji-$version-macos-arm64.dmg" <<< "$files"; then echo "$tag has its app."; exit; fi
read -r identity authority < <(security find-identity -v -p codesigning | sed -nE "s/^.* ([0-9A-F]{40}) \"(Developer ID Application: [^\"]+ \($team\))\".*/\1 \2/p") || true
if [[ -z "$identity" ]]; then echo "The keychain has no Developer ID Application certificate of the team $team." >&2; exit 1; fi

work=$(mktemp -d "${WORK:-${TMPDIR:-/tmp}}/kaji-desktop.XXXXXX")
tree=$work/kaji
finish() {
  # shellcheck disable=SC2046 # one argument per process
  kill $(jobs -p) 2>/dev/null || true
  git -C "$here" worktree remove --force "$tree" 2>/dev/null || true
  rm -rf "$work"
}
trap finish EXIT
git -C "$here" fetch -q origin main "refs/tags/$tag:refs/tags/$tag"
git -C "$here" worktree add -q --detach "$tree" "$tag"
cd "$tree"
commit=$(git rev-parse HEAD)
git merge-base --is-ancestor HEAD origin/main

tests() (
  unset NSGO_NOTARY_KEY NSGO_NOTARY_KEY_ID NSGO_NOTARY_ISSUER SENTRY_DSN KAJI_HOME KAJI_HOST
  if "$here/clients-passed.sh" HEAD ade shared; then return; fi
  for part in ade shared; do
    # shellcheck disable=SC2086 # TEST_ON is a command with its arguments.
    ${TEST_ON:-} .github/scripts/test-clients.sh "$part"
  done
)
tests > "$work/tests.log" 2>&1 &
testing=$!

releases=apps/ade/dist/releases
server=github.com/yldm-ai/kaji/packages/daemon/server
ldflags="-X $server.Version=$version -X $server.Channel=release -X $server.Commit=$commit"
if [[ -n "$SENTRY_DSN" ]]; then ldflags+=" -X github.com/yldm-ai/kaji/apps/internal/system/errtrack.DSN=$SENTRY_DSN"; fi
go build -o "$work/nsgo" github.com/nsgo-dev/nsgo/cmd/nsgo
# Apple's notary and the timestamps of the signatures fail now and then. What is compiled stays in Go's cache.
for pause in 60 300 0; do
  rm -rf apps/ade/dist
  if NSGO_UPDATES_KEY=${NSGO_UPDATES_KEY:-$(security find-generic-password -s dev.yldm.kaji.nsgo-updates -a Kaji -w)} \
    "$work/nsgo" build -channel direct -version "$version" -sign "$identity" -target "$targets" -ldflags "$ldflags" apps/ade; then break; fi
  if [[ "$pause" == 0 ]]; then exit 1; fi
  echo "The build failed and starts again in $pause seconds." >&2
  sleep "$pause"
done
"$here/finish-desktop.sh" "$releases"

app="apps/ade/dist/Kaji-$version-macos_arm64/Kaji.app"
codesign --verify --deep --strict "$app"
for file in "$app" "$app/Contents/MacOS/kaji-cli"; do
  details=$(codesign -dvv "$file" 2>&1)
  grep -F "Authority=$authority" <<< "$details"
done
[[ "$(plutil -extract CFBundleShortVersionString raw -o - "$app/Contents/Info.plist")" == "$version" ]]
dmg="$releases/kaji-$version-macos-arm64.dmg"
xcrun stapler validate "$dmg"
spctl --assess --type open --context context:primary-signature --verbose=2 "$dmg"
"$work/nsgo" publish preflight updates -target "$targets" -channel direct -version "$version" apps/ade
"$here/carry-desktop.sh" "$targets" "$releases"

echo "$version is built. It waits for the tests of the clients."
if ! wait "$testing"; then
  tail -n 60 "$work/tests.log" >&2
  echo "The tests of the clients did not pass for $tag, so nothing is published." >&2
  exit 1
fi

"$here/attach-desktop.sh" "$releases" "$tag"
# The daemon went on to a newer version meanwhile, most of the time.
latest=$(gh api "repos/$GITHUB_REPOSITORY/releases/latest" --jq .tag_name)
if [[ "$latest" != "$tag" && "$("$here/attach-desktop.sh" --behind)" == "$latest" ]]; then
  "$here/attach-desktop.sh" "$releases" "$latest"
fi
