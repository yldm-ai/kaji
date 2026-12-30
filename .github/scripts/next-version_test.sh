#!/usr/bin/env bash
set -euo pipefail
script=$(cd "$(dirname "$0")" && pwd)/next-version.sh
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
cd "$dir"
git init -q
git config user.name test
git config user.email test@example.invalid
git config commit.gpgsign false
git config tag.gpgsign false
mkdir -p apps/kaji apps/ade packages/protocol

# commit commits the version $1 with the title $2 and the text $3, on the day $day.
day=1
commit() {
  printf 'name: Kaji\nversion: %s\n' "$1" > apps/kaji/nsgo.yaml
  git add -A
  GIT_COMMITTER_DATE="$((1700000000 + day * 86400)) +0000" git commit -q --allow-empty -m "${2:-fix: $1}" -m "${3:-}"
}
expect() {
  local got
  got=$("$script" "${3:-HEAD}" 2>/dev/null) || got=error
  if [[ "$got" != "$2" ]]; then
    echo "$1: got \"$got\", want \"$2\"" >&2
    exit 1
  fi
}

commit 0.1.0.1
expect 'no release yet' 0.1.0.100
git tag v0.1.0.1
expect 'already released' ''
older=$(git rev-parse HEAD)
commit 0.1.0.1
expect 'counts from 100 after the first releases' 0.1.0.100
git tag v0.1.0.999
commit 0.1.0.1
git tag v0.1.0.1000
expect 'released in a later commit' '' "$older"
commit 0.1.0.1
expect 'builds order as numbers' 0.1.0.1001
git tag v0.1.0.9999-beta
git tag v9.0.0
expect 'other tags do not count' 0.1.0.1001
commit 0.2.0.0
expect 'raised by hand' 0.2.0.100
git tag v0.2.0.100
commit 0.2.0.0
expect 'build after a raise' 0.2.0.101
commit 0.1.5.0
expect 'a version below the newest release does not count' 0.2.0.101
commit 0.3.0
expect 'three numbers' error
protocol() { printf 'const (\n\tProtocolVersion = 9\n\tMinProtocolVersion = %s\n)\n' "$1" > packages/protocol/version.go; }
protocol 1
commit 0.2.0.0
expect 'version 1 is what releases without the file speak' 0.2.0.101
git tag v0.2.0.101
protocol 2
commit 0.2.0.0
expect 'a build must not shut out older apps' error
commit 0.3.0.0
expect 'a raised version may' 0.3.0.100
git tag v0.3.0.100
commit 0.3.0.0
expect 'build after that' 0.3.0.101

commit 0.3.0.0 'feat(app): one'
expect 'a feature on the same day' 0.3.0.101
git tag v0.3.0.101
day=2
commit 0.3.0.0 'fix: two'
expect 'no new feature since the release' 0.3.0.102
commit 0.3.0.0 'feature: three'
expect 'a title that only looks like a feature' 0.3.0.102
commit 0.3.0.0 'fix: four' 'feat: a line of the text'
expect 'a text does not make a feature' 0.3.0.102
commit 0.3.0.0 'feat: five'
commit 0.3.0.0 'fix: six'
expect 'a feature a day later' 0.3.1.100
git tag v0.3.1.100
commit 0.3.0.0 'feat: seven'
expect 'another feature on that day' 0.3.1.101
git tag v0.3.1.101
day=7
commit 0.3.0.0 'feat: eight'
expect 'six days after 0.3 began' 0.3.2.100
git tag v0.3.2.100
day=8
commit 0.3.0.0 'fix: nine'
expect 'a week without a feature' 0.3.2.101
commit 0.3.0.0 'feat(app): ten'
expect 'a feature a week after 0.3 began' 0.4.0.100
git tag v0.4.0.100
commit 0.3.0.0 'refactor(app)!: eleven'
expect 'a breaking change' 0.5.0.100
git tag v0.5.0.100
commit 0.3.0.0 'fix: twelve' 'BREAKING CHANGE: a folder moved'
expect 'a breaking change named in the text' 0.6.0.100
git tag v0.6.0.100
protocol 3
commit 0.3.0.0 'feat!: thirteen'
expect 'no rise by itself shuts out older apps' error
commit 1.0.0.0
expect 'raised by hand to 1' 1.0.0.100
git tag v1.0.0.100
mkdir -p apps/studio
printf 'name: Kaji Studio\nversion: 0.1.0.0\n' > apps/studio/nsgo.yaml
commit 1.0.0.0
git tag v1.0.0.101
[[ $("$script" HEAD studio) == 0.1.0.100 ]]
git tag studio-v0.1.0.100
[[ -z $("$script" HEAD studio) ]]
commit 1.0.0.0
[[ $("$script" HEAD studio) == 0.1.0.101 ]]
git tag studio-v0.1.0.101
expect 'a Studio release does not consume a desktop release' 1.0.0.102
git tag v1.0.0.102
git mv apps/kaji/nsgo.yaml apps/ade/nsgo.yaml
git commit -qm 'refactor: move the desktop app'
expect 'the desktop app at its new place' 1.0.0.103
git mv apps/ade/nsgo.yaml apps/kaji/nsgo.yaml
git commit -qm 'refactor: move it back'
day=9
commit 1.0.0.0 'feat(studio): add a room'
[[ $("$script" HEAD studio) == 0.1.1.100 ]]
# Muse and Ops can ship independently on the same commit.
for client in muse ops; do
  mkdir -p "apps/$client"
  printf 'version: 0.1.0.0\n' > "apps/$client/nsgo.yaml"
done
commit 1.0.0.0
for client in muse ops; do
  [[ $("$script" HEAD "$client") == 0.1.0.100 ]]
  git tag "$client-v0.1.0.100"
  [[ -z $("$script" HEAD "$client") ]]
done
# Individual views must never consume a release number, even with an old manifest.
for client in coordinator flow arena automation canvas chat inbox pilot review; do
  mkdir -p "apps/$client"
  printf 'version: 0.1.0.0\n' > "apps/$client/nsgo.yaml"
done
commit 1.0.0.0
for client in coordinator flow arena automation canvas chat inbox pilot review; do
  if "$script" HEAD "$client" >/dev/null 2>&1; then
    echo "$client is a view, not a release" >&2
    exit 1
  fi
done
if "$script" HEAD unknown >/dev/null 2>&1; then
  echo "an unknown app must not get a Desktop version" >&2
  exit 1
fi
commit 1.0.0.0
[[ $("$script" HEAD studio) == 0.1.1.100 ]]
echo ok
