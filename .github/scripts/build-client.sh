#!/usr/bin/env bash
# Builds, signs, notarizes and checks a client for computers from the commit that is checked out in the current folder, into apps/CLIENT/dist/releases. `kaji rollout` and release-desktop.sh run it on a Mac of the maintainers, and desktop-update.yml and studio-release.yml on GitHub. publish-client.sh publishes the result.
#
#   build-client.sh --check           says what this computer lacks for it
#   build-client.sh CLIENT VERSION
#
# It takes from the environment:
#   NSGO_UPDATES_KEY                  signs the list by which installed apps update themselves; without it the keychain gives it, as dev.yldm.kaji.nsgo-updates
#   NSGO_NOTARY_KEY, NSGO_NOTARY_KEY_ID, NSGO_NOTARY_ISSUER    the App Store Connect API key; what is missing comes from NSGO_APP_STORE_KEY, NSGO_APP_STORE_KEY_ID and NSGO_APP_STORE_ISSUER, then from ~/.appstoreconnect/private_keys/AuthKey_<ID>.p8 and, for the issuer, from the keychain as dev.yldm.kaji.notary-issuer, or
#   KAJI_NOTARY_PROFILE               a profile that `xcrun notarytool store-credentials` made
#   SENTRY_DSN                        where the desktop app sends reports of crashes; may be missing
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
fail() { echo "::error::$*" >&2; exit 1; }

[[ "$(uname -s)" == Darwin ]] || fail "The clients for computers are built on a Mac."
# Installed apps take an update only from the team that signed them, and a computer can have certificates of several.
team=LXCL4Z68GU
# codesign refuses a name that several certificates share, so it gets the fingerprint.
identity=$(security find-identity -v -p codesigning | sed -nE "s/^.* ([0-9A-F]{40}) \"Developer ID Application: .*\\($team\\)\".*/\\1/p" | head -1)
[[ -n "$identity" ]] || fail "No keychain that is open has the Developer ID Application certificate of the team $team."
# A session over SSH or of an agent sees the certificate but gets neither its key nor anything else of the login keychain. Without this try the build would find out only after the tests.
probe=$(mktemp -d)
trap 'rm -rf "$probe"' EXIT
cp /usr/bin/true "$probe/program"
said=$(codesign --force --sign "$identity" "$probe/program" 2>&1) || fail "The keychain does not let this session sign with the certificate of the team $team (${said##*: }). Build from the graphical session of this Mac, in its Terminal or as a LaunchAgent, or unlock the keychain with \`security unlock-keychain\`."
notarize=()
if [[ -n "${KAJI_NOTARY_PROFILE:-}" ]]; then
  notarize=(-notarize "$KAJI_NOTARY_PROFILE")
else
  key=${NSGO_NOTARY_KEY:-}
  key_id=${NSGO_NOTARY_KEY_ID:-}
  # A key and an ID of different keys do not fit together, so both come from one place.
  if [[ -z "$key$key_id" ]]; then key=${NSGO_APP_STORE_KEY:-} key_id=${NSGO_APP_STORE_KEY_ID:-}; fi
  if [[ -z "$key" ]]; then
    # Apple's own tools look for keys in this folder.
    keys=("$HOME/.appstoreconnect/private_keys"/AuthKey_${key_id:-*}.p8)
    [[ -f "${keys[0]}" ]] || fail "Apple's notary needs KAJI_NOTARY_PROFILE, NSGO_NOTARY_KEY or ${keys[0]}."
    (( ${#keys[@]} == 1 )) || fail "$HOME/.appstoreconnect/private_keys has several keys, so NSGO_NOTARY_KEY_ID has to name the one for Apple's notary."
    key=${keys[0]}
  fi
  if [[ -z "$key_id" && "$key" =~ AuthKey_([A-Z0-9]+)\.p8$ ]]; then key_id=${BASH_REMATCH[1]}; fi
  [[ -n "$key_id" ]] || fail "Apple's notary needs the ID of the key in NSGO_NOTARY_KEY_ID."
  issuer=${NSGO_NOTARY_ISSUER:-${NSGO_APP_STORE_ISSUER:-}}
  if [[ -z "$issuer" ]]; then issuer=$(security find-generic-password -s dev.yldm.kaji.notary-issuer -a Kaji -w 2>/dev/null) || true; fi
  [[ -n "$issuer" ]] || fail "Apple's notary needs the issuer of the key $key_id, in NSGO_NOTARY_ISSUER or in the keychain as dev.yldm.kaji.notary-issuer."
  export NSGO_NOTARY_KEY="$key" NSGO_NOTARY_KEY_ID="$key_id" NSGO_NOTARY_ISSUER="$issuer"
fi
if [[ -z "${NSGO_UPDATES_KEY:-}" ]]; then
  NSGO_UPDATES_KEY=$(security find-generic-password -s dev.yldm.kaji.nsgo-updates -a Kaji -w 2>/dev/null) || true
  [[ -n "$NSGO_UPDATES_KEY" ]] || fail "Neither NSGO_UPDATES_KEY nor the keychain has the key for updates, so installed apps would refuse the app."
fi
if [[ "$1" == --check ]]; then exit; fi

client=$1
version=$2
work=$(mktemp -d)
trap 'rm -rf "$probe" "$work"' EXIT
commit=$(git rev-parse HEAD)
server=github.com/yldm-ai/kaji/packages/daemon/server
if [[ "$client" == ade ]]; then
  # One signed list names the packages of all, see carry-desktop.sh.
  targets=macos_arm64,linux_x64,linux_arm64
  id=dev.yldm.kaji
  ldflags="-X $server.Version=$version"
  if [[ -n "${SENTRY_DSN:-}" ]]; then ldflags+=" -X github.com/yldm-ai/kaji/apps/internal/system/errtrack.DSN=$SENTRY_DSN"; fi
else
  targets=macos_arm64
  id=ai.yldm.kaji.$client
  backend=$("$here/backend-version.sh" "$commit")
  ldflags="-X github.com/yldm-ai/kaji/apps/internal/system/localdaemon.backendVersion=$backend -X $server.Version=$backend"
fi
ldflags+=" -X $server.Channel=release -X $server.Commit=$commit"
go build -o "$work/nsgo" github.com/nsgo-dev/nsgo/cmd/nsgo

# Apple's notary and the timestamps of the signatures fail now and then. What is compiled stays in Go's cache.
for pause in 60 300 0; do
  rm -rf "apps/$client/dist"
  if NSGO_UPDATES_KEY=$NSGO_UPDATES_KEY "$work/nsgo" build -channel direct -version "$version" -sign "$identity" ${notarize[@]+"${notarize[@]}"} -target "$targets" -ldflags "$ldflags" "apps/$client"; then break; fi
  if [[ "$pause" == 0 ]]; then exit 1; fi
  echo "::warning::The build failed and starts again in $pause seconds."
  sleep "$pause"
done
releases=apps/$client/dist/releases
if [[ "$client" == ade ]]; then "$here/finish-desktop.sh" "$releases"; fi

# What goes out is checked as a Mac checks it that downloads it.
apps=("apps/$client/dist"/*-macos_arm64/*.app)
[[ ${#apps[@]} == 1 && -d "${apps[0]}" ]] || fail "The build made no app, or several."
app=${apps[0]}
codesign --verify --deep --strict --verbose=2 "$app"
for file in "$app" "$app/Contents/MacOS/kaji-cli"; do
  details=$(codesign -dvv "$file" 2>&1)
  grep -qxF "TeamIdentifier=$team" <<< "$details" || fail "$file is not signed by the team $team."
done
[[ "$(plutil -extract CFBundleIdentifier raw -o - "$app/Contents/Info.plist")" == "$id" ]] || fail "$app is not $id."
[[ "$(plutil -extract CFBundleShortVersionString raw -o - "$app/Contents/Info.plist")" == "$version" ]] || fail "$app is not $version."
installers=("$releases"/*-"$version"-macos-arm64.dmg)
[[ ${#installers[@]} == 1 && -f "${installers[0]}" ]] || fail "The build made no disk image of $version, or several."
xcrun stapler validate "${installers[0]}"
spctl --assess --type open --context context:primary-signature --verbose=2 "${installers[0]}"
NSGO_UPDATES_KEY=$NSGO_UPDATES_KEY "$work/nsgo" publish preflight updates -target "$targets" -channel direct -version "$version" "apps/$client"
if [[ "$client" == ade ]]; then "$here/carry-desktop.sh" "$targets" "$releases"; fi
[[ -s "$releases/nsgo-update.yaml" ]] || fail "The build made no signed list."
