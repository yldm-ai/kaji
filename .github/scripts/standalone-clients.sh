#!/usr/bin/env bash
# Prints the clients with an update feed of their own that no release has from commit $1 or a later one, each with the part of clients.yml that tests it: "studio studio", "muse others".
#
# `kaji rollout` releases them after a release of the daemon. One that has never been released is left out: somebody makes it public by releasing it once by hand (studio-release.yml). A client for which next-version.sh gives no version by itself is left out with a warning, so that it keeps back no other. Those in `paused` are left out until their name is taken out again; studio-release.yml still releases them by hand.
set -euo pipefail
sha=$1
here=$(cd "$(dirname "$0")" && pwd)
paused=(studio)
while read -r client; do
  if [[ " ${paused[*]} " == *" $client "* ]]; then
    echo "$client is paused and not released." >&2
    continue
  fi
  if [[ -z "$(git tag --list "$client-v*")" ]]; then
    echo "$client has no release yet and waits for one by hand." >&2
    continue
  fi
  if ! version=$("$here/next-version.sh" "$sha" "$client"); then
    echo "::warning::$client has no version to be released as." >&2
    continue
  fi
  [[ -n "$version" ]] || continue
  case "$client" in
    studio) part=studio ;;
    *) part=others ;;
  esac
  echo "$client $part"
done < <(git grep -hoE '/releases/download/[a-z]+-feed/' "$sha" -- 'apps/*/nsgo.yaml' | sed -E 's|.*/([a-z]+)-feed/|\1|' | sort -u)
