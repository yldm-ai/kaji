#!/usr/bin/env bash
# Publishes what build-client.sh built from the commit that is checked out in the current folder.
#
#   publish-client.sh CLIENT VERSION
#
# The desktop app goes into the release of the daemon with its number, and into the latest one and those in their trial when they are newer. Every other client gets a release of its own and the feed that its installed apps read. It needs the sign-in of gh and GITHUB_REPOSITORY.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
client=$1
version=$2
releases=apps/$client/dist/releases
if [[ "$client" == ade ]]; then
  "$here/attach-desktop.sh" "$releases" "v$version"
  # A later version in its trial took its app before this one was there, and becomes the latest release with it. One that is packed from now on carries the app from this release.
  trials=$(gh api "repos/$GITHUB_REPOSITORY/releases?per_page=30" --jq '.[] | select(.prerelease and (.draft | not)) | .tag_name')
  while read -r tag; do
    if [[ "$tag" =~ ^v[0-9.]+$ && "$tag" != "v$version" && "$(printf '%s\n' "v$version" "$tag" | sort -V | tail -1)" == "$tag" ]]; then
      "$here/attach-desktop.sh" "$releases" "$tag"
    fi
  done <<< "$trials"
  # The daemon went on to a newer version meanwhile, most of the time. This comes last, as a trial can end at any moment.
  latest=$(gh api "repos/$GITHUB_REPOSITORY/releases/latest" --jq .tag_name)
  if [[ "$latest" != "v$version" && "$("$here/attach-desktop.sh" --behind)" == "$latest" ]]; then
    "$here/attach-desktop.sh" "$releases" "$latest"
  fi
  exit
fi
commit=$(git rev-parse HEAD)
name=$(sed -n 's/^name: *//p' "apps/$client/nsgo.yaml")
[[ "$name" == "Kaji "* ]]
installers=("$releases"/*-"$version"-macos-arm64.dmg)
[[ ${#installers[@]} == 1 && -f "${installers[0]}" ]]
export GH_REPO=$GITHUB_REPOSITORY
# again COMMAND...: GitHub refuses or breaks off an upload now and then.
again() {
  local try
  for try in 1 2 3 4; do
    if "$@"; then return; fi
    if (( try == 4 )); then return 1; fi
    sleep $(( ${PUBLISH_PAUSE:-20} * try * try ))
  done
}
tag="$client-v$version"
feed="$client-feed"
# A stable, separate asset URL keeps GitHub's latest release and the Desktop updater untouched.
if ! gh release view "$feed" >/dev/null; then
  gh release create "$feed" --target "$commit" --title "$name updates" --prerelease --latest=false --notes "Signed update feed for $name."
fi
# The release waits as a draft, which makes no tag, until the feed has the version. When GitHub refuses it, the feed still offers the version before.
draft() {
  case "$(gh release view "$tag" --json isDraft --jq .isDraft 2>/dev/null)" in
    true) gh release delete "$tag" --yes || return ;;
    false) echo "$tag is already out" >&2; return 1 ;;
  esac
  gh release create "$tag" --draft --target "$commit" --title "$name $version" --latest=false --generate-notes "${installers[0]}" "$releases/nsgo-update.yaml"
}
again draft
again gh release upload "$feed" "${installers[0]}" --clobber
# The list comes after the disk image, because an app that reads it asks for that next.
again gh release upload "$feed" "$releases/nsgo-update.yaml" --clobber
# The tag comes last: a commit that has it counts as released, so nothing would try again to fill the feed.
again gh release edit "$tag" --draft=false --latest=false
# The list names only the newest image. The others are for apps that read it just before.
gh release view "$feed" --json assets --jq '.assets[].name' | grep -E -- '-macos-arm64\.dmg$' | sort -rV | tail -n +6 | while read -r old; do
  gh release delete-asset "$feed" "$old" --yes || echo "$feed still has $old" >&2
done || true
