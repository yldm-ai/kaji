#!/usr/bin/env bash
# Builds the desktop app for a release of the daemon that is out, on this Mac and without GitHub's runners, and puts it into that release and into the latest one, where installed apps find it within an hour. See .agents/notes/implemented/feature/2026-12-30-the-desktop-app-follows-the-daemon.md.
#
#   release-desktop.sh TAG
#
# The app is built from a checkout of TAG of its own, so changes and branches here do not matter. It is uploaded only when the tests of the clients passed for the commit, here or on GitHub, and its signature and notarization are right.
#
# `kaji rollout` does this by itself after each release, for the other clients too. This is for one release by hand.
#
# The keychain of this Mac holds the Developer ID certificate and, as dev.yldm.kaji.nsgo-updates, the key that signs updates. The environment gives the rest, see build-client.sh for the notary:
#
#   NSGO_NOTARY_KEY, NSGO_NOTARY_KEY_ID, NSGO_NOTARY_ISSUER   the App Store Connect key that notarizes: its file, its ID and its issuer
#   SENTRY_DSN   where crash reports go, or "" for a build that reports none
#   WORK         a folder with 15 GB of room, by default a temporary one
#   TEST_ON      a command that runs its arguments on another computer in the same folder, such as rbuild: the tests wait in real time, which a Mac that builds exceeds
set -euo pipefail
tag=$1
if [[ ! "$tag" =~ ^v(0|[1-9][0-9]*)(\.(0|[1-9][0-9]*)){3}$ ]]; then echo "\"$tag\" is no release of the daemon." >&2; exit 2; fi
version=${tag#v}
: "${SENTRY_DSN?Set it to nothing for a build without crash reports}"
export GITHUB_REPOSITORY=yldm-ai/kaji
here=$(cd "$(dirname "$0")" && pwd)

if [[ "$(gh api "repos/$GITHUB_REPOSITORY/releases/tags/$tag" --jq '.draft or .prerelease')" != false ]]; then echo "$tag is not released." >&2; exit 1; fi
files=$(gh api "repos/$GITHUB_REPOSITORY/releases/tags/$tag" --jq '.assets[].name')
if grep -qxF "kaji-$version-macos-arm64.dmg" <<< "$files"; then echo "$tag has its app."; exit; fi
"$here/build-client.sh" --check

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
git merge-base --is-ancestor HEAD origin/main

tests() (
  unset NSGO_UPDATES_KEY KAJI_NOTARY_PROFILE NSGO_NOTARY_KEY NSGO_NOTARY_KEY_ID NSGO_NOTARY_ISSUER SENTRY_DSN KAJI_HOME KAJI_HOST
  if "$here/clients-passed.sh" HEAD ade shared; then return; fi
  for part in ade shared; do
    # shellcheck disable=SC2086 # TEST_ON is a command with its arguments.
    ${TEST_ON:-} .github/scripts/test-clients.sh "$part"
  done
)
tests > "$work/tests.log" 2>&1 &
testing=$!

"$here/build-client.sh" ade "$version"
echo "$version is built. It waits for the tests of the clients."
if ! wait "$testing"; then
  tail -n 60 "$work/tests.log" >&2
  echo "The tests of the clients did not pass for $tag, so nothing is published." >&2
  exit 1
fi

"$here/publish-client.sh" ade "$version"
