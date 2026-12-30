#!/usr/bin/env bash
# Fails when a pull request changes the phone's app and its description does not show that somebody tried it in the iOS simulator.
#
#   phone-pr-evidence.sh FILES BODY
#
# FILES has the names of the changed files, one per line, and BODY the description. It needs a section "## iOS simulator" with a line "Device:", a line "Result: PASS", at least one step as a list item, and a picture. A change of shared code that the phone does not show says instead "Phone UI: unchanged, because ...", which is not enough for files that only the phone has.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
ui=$("$here/phone-ui-files.sh" < "$1")
if [[ -z "$ui" ]]; then echo "This pull request does not change the phone app."; exit 0; fi

# Comments of the template are no evidence.
body=$(tr -d '\r' < "$2" | perl -0pe 's/<!--.*?(-->|\z)//gs')
section=$(awk 'tolower($0) ~ /^##[[:space:]]+ios simulator[[:space:]]*$/ { on = 1; next } /^##?[[:space:]]/ { on = 0 } on' <<< "$body")
own=$(grep -E '^apps/(companion|internal/ui/phone)/' <<< "$ui" || true)
if [[ -z "$own" ]] && grep -qiE '^Phone UI: unchanged, because [^[:space:]].{9,}' <<< "$body"; then
  echo "Shared code changed, and the description says why the phone shows nothing of it. The next acceptance for TestFlight looks at it again."
  exit 0
fi

missing=()
if ! grep -qiE '^([-*] )?\**Device:\**[[:space:]]*[^[:space:]]' <<< "$section"; then missing+=('"Device:" with the simulator and its iOS version'); fi
if ! grep -qE '^([-*] )?\**Result:\**[[:space:]]*\**PASS\b' <<< "$section"; then missing+=('"Result: PASS"'); fi
if ! grep -E '^[[:space:]]*([-*]|[0-9]+\.)[[:space:]]+[^[:space:]]' <<< "$section" | grep -qviE '^[-*] \**(Device|Result):'; then missing+=('the steps you tapped through, as a list'); fi
if ! grep -qiE '!\[[^]]*\]\(https?://[^)]+\)|<img[^>]+src="?https?://' <<< "$section"; then missing+=('a screenshot of the simulator'); fi
if (( ${#missing[@]} )); then
  echo "This pull request changes the phone app:" >&2
  head -10 <<< "$ui" | sed 's/^/  /' >&2
  echo 'Its description needs a section "## iOS simulator" with:' >&2
  printf '  - %s\n' "${missing[@]}" >&2
  if [[ -z "$own" ]]; then echo 'If the phone shows nothing of it, write a line "Phone UI: unchanged, because ..." instead.' >&2; fi
  exit 1
fi
echo "The description shows the change in the iOS simulator."
