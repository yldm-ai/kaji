#!/usr/bin/env bash
set -euo pipefail
script=$(cd "$(dirname "$0")" && pwd)/phone-pr-evidence.sh
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT

# expect WANT WHAT FILE..., with the description on standard input.
expect() {
  local want=$1 what=$2 got=passed
  shift 2
  printf '%s\n' "$@" > "$dir/files"
  cat > "$dir/body"
  "$script" "$dir/files" "$dir/body" > "$dir/out" 2>&1 || got=refused
  if [[ "$got" != "$want" ]]; then echo "$what: $got, want $want" >&2; cat "$dir/out" >&2; exit 1; fi
}
page=apps/internal/ui/phone/pages/team.go
shared=apps/internal/state/nodes.go
picture='![Team](https://example.invalid/team.png)'

expect passed 'nothing of the phone' packages/daemon/server/server.go apps/internal/ui/desktop/screens/home.go apps/companion/scenarios_test.go apps/internal/ui/phone/DESIGN.md <<< 'A fix.'
expect refused 'a page of the phone without a word' "$page" <<< 'A fix.'
expect refused 'an empty description' "$page" < /dev/null
expect passed 'everything there' "$page" <<BODY
## What changes
A fix.

## iOS simulator

Device: iPhone 18 Pro, iOS 27.0
Result: PASS

1. Opened Team
2. Pressed a bot

$picture

## Tests
BODY
expect passed 'with bullets, bold words and an HTML picture' "$page" <<'BODY'
## iOS Simulator
- **Device:** iPhone 18 Pro, iOS 27.0
- **Result:** PASS
- Opened Team
<img width="195" src="https://example.invalid/team.png">
BODY
expect refused 'a failure' "$page" <<BODY
## iOS simulator
Device: iPhone 18 Pro
Result: FAIL
- Opened Team
$picture
BODY
expect refused 'no picture' "$page" <<'BODY'
## iOS simulator
Device: iPhone 18 Pro
Result: PASS
- Opened Team
BODY
expect refused 'no steps, only the two lines as a list' "$page" <<BODY
## iOS simulator
- Device: iPhone 18 Pro
- Result: PASS

$picture
BODY
expect refused 'a picture in another section' "$page" <<BODY
## iOS simulator
Device: iPhone 18 Pro
Result: PASS
- Opened Team
## Before
$picture
BODY
expect refused 'the template as it is' "$page" <<BODY
## iOS simulator
<!--
Device: iPhone 18 Pro
Result: PASS
- Opened Team
$picture
-->
BODY
expect passed 'shared code that the phone does not show' "$shared" <<< 'Phone UI: unchanged, because only the desktop reads this list.'
expect refused 'the same without a reason' "$shared" <<< 'Phone UI: unchanged, because no'
expect refused 'the same for a page of the phone' "$shared" "$page" <<< 'Phone UI: unchanged, because only the desktop reads this list.'
