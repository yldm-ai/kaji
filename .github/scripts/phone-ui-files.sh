#!/usr/bin/env bash
# Reads names of files, one per line, and prints those that the phone's app is made of: its own, what the clients share, the local packages it imports, and the versions of its modules. Tests, the desktop's layout, the store's texts and the acceptance itself are not among them.
#
# With --hash and a commit it prints one hash over all of these files in that commit instead. Two commits with the same hash show the same app, also when one of them is the squashed copy of the other.
set -euo pipefail

phone_ui() {
  awk '
    /_test\.go$/ || /\.md$/ { next }
    /^apps\/companion\/(acceptance|store)\// { next }
    /^apps\/internal\/(uitest|changelog|ui\/desktop)\// { next }
    /^apps\/(companion|internal)\// || /^apps\/go\.(mod|sum)$/ { print }
    /^packages\/(client|protocol|relay|sshtunnel)\// { print }
    /^packages\/daemon\/(agents\/browserauto|agents\/frontmatter|release\/backendrelease|repo\/gitremote)\// { print }
  '
}

if [[ "${1:-}" == --hash ]]; then
  commit=$(git rev-parse --verify "$2^{commit}")
  top=$(git rev-parse --show-toplevel)
  # A name with other letters than ASCII is quoted by Git unless told not to.
  names=$(git -C "$top" -c core.quotePath=false ls-tree -r --name-only "$commit" -- apps packages | phone_ui)
  if [[ -z "$names" ]]; then echo "no files of the phone's app in $commit" >&2; exit 1; fi
  git -C "$top" -c core.quotePath=false ls-tree -r "$commit" -- apps packages | awk -F '\t' 'NR == FNR { ui[$0]; next } $2 in ui' <(printf '%s\n' "$names") - | git hash-object --stdin
else
  phone_ui
fi
