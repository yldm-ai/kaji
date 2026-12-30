#!/usr/bin/env bash
# Prints the clients with an update feed of their own that no release has from commit $1 or a later one, each with the part of clients.yml that tests it: "studio studio", "muse others".
#
# `kaji rollout` releases them after a release of the daemon. A client for which next-version.sh gives no version by itself is left out with a warning, so that it keeps back no other.
set -euo pipefail
sha=$1
here=$(cd "$(dirname "$0")" && pwd)
while read -r client; do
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
