#!/usr/bin/env bash
# Checks from another computer that the way to the computer of the daemon is open for Kaji and for nothing else. It changes nothing and needs no pairing. The link of render.sh comes from standard input:
#
#   deploy/anytls/smoke.sh < link.txt
#
# KAJI_BIN names another kaji-cli.
set -euo pipefail

kaji=$(command -v "${KAJI_BIN:-kaji-cli}") || {
  echo "smoke.sh: kaji-cli is not installed; name it with KAJI_BIN" >&2
  exit 2
}
IFS= read -r link || [[ -n $link ]]
[[ $link =~ ^anytls://([^@/]+)@([^/]+)/\?daemon=([^\&]+)\&pinSHA256=([0-9a-f]{64})$ ]] || {
  echo "smoke.sh: standard input is not a link of render.sh" >&2
  exit 2
}
password=${BASH_REMATCH[1]} server=${BASH_REMATCH[2]} daemon=${BASH_REMATCH[3]} pin=${BASH_REMATCH[4]}

# An empty home has no credential that could let these checks in.
home=$(mktemp -d)
trap 'rm -rf "$home"' EXIT
failed=0

# expect NAME WANT PASSWORD DAEMON PIN: a request that way has to fail with WANT.
expect() {
  local got
  if got=$(env -i PATH="$PATH" HOME="$home" KAJI_HOST="anytls://$3@$server/?daemon=$4&pinSHA256=$5" timeout 20 "$kaji" host ls 2>&1); then
    echo "FAIL $1: the daemon let it in"
  elif [[ $got == *"$2"* ]]; then
    echo "ok   $1"
    return
  else
    # The errors of Kaji never quote the AnyTLS password.
    echo "FAIL $1: ${got:-no answer within 20 seconds}"
  fi
  failed=1
}

expect 'the daemon answers and asks to pair' 'a device credential is required' "$password" "$daemon" "$pin"
expect 'a wrong AnyTLS password is refused' 'check the AnyTLS password' wrong "$daemon" "$pin"
expect 'another certificate is refused' 'is not the one with the saved fingerprint' "$password" "$daemon" "$(printf '0%.0s' {1..64})"
expect 'SSH is closed' 'could not reach the computer: rejected' "$password" "${daemon%:*}:22" "$pin"
expect 'the web interface of Proxmox is closed' 'could not reach the computer: rejected' "$password" "${daemon%:*}:8006" "$pin"
expect 'the loopback interface is closed' 'could not reach the computer: rejected' "$password" "127.0.0.1:${daemon##*:}" "$pin"
exit "$failed"
