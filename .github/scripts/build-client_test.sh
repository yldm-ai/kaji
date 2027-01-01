#!/usr/bin/env bash
# Runs build-client.sh and publish-client.sh with stand-ins for the tools of a Mac, for NSGo and for gh.
set -euo pipefail
scripts=$(cd "$(dirname "$0")" && pwd)
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
mkdir -p "$dir/bin" "$dir/home" "$dir/repo"/{.github/scripts,apps/ade,apps/studio}
export DATA="$dir" HOME="$dir/home" PATH="$dir/bin:$PATH" GITHUB_REPOSITORY=yldm-ai/kaji PUBLISH_PAUSE=0
cp "$scripts"/{build-client,publish-client,backend-version}.sh "$dir/repo/.github/scripts/"
cd "$dir/repo"
printf 'name: Kaji\nversion: 0.2.0.0\n' > apps/ade/nsgo.yaml
printf 'name: Kaji Studio\nversion: 0.1.0.0\n' > apps/studio/nsgo.yaml
echo dist > .gitignore
for script in finish-desktop carry-desktop; do printf '#!/bin/sh\necho "%s $*" >> "$DATA/calls"\n' $script > .github/scripts/$script.sh; done
cat > .github/scripts/attach-desktop.sh <<'A'
#!/bin/sh
if [ "$1" = --behind ]; then echo "$BEHIND"; else echo "attach $*" >> "$DATA/calls"; fi
A
chmod +x .github/scripts/*.sh
git init -q
git add .
git -c user.name=t -c user.email=t@example.invalid -c commit.gpgsign=false commit -qm a
git tag v0.2.4.113
commit=$(git rev-parse HEAD)

tool() { cat > "$dir/bin/$1"; chmod +x "$dir/bin/$1"; }
tool uname <<< $'#!/bin/sh\necho Darwin'
tool security <<'K'
#!/bin/sh
case "$*" in
  find-identity*) cat "$DATA/identities" ;;
  *notary-issuer*) cat "$DATA/issuer" 2>/dev/null ;;
  *) cat "$DATA/keychain" 2>/dev/null ;;
esac
K
tool sleep <<< $'#!/bin/sh\n'
tool xcrun <<< $'#!/bin/sh\necho "xcrun $*" >> "$DATA/calls"'
tool spctl <<< $'#!/bin/sh\necho "spctl $*" >> "$DATA/calls"'
tool codesign <<'S'
#!/bin/sh
case "$1" in
  -dvv) echo "TeamIdentifier=$SIGNED_BY" >&2 ;;
  --force) if [ -f "$DATA/locked" ]; then echo "$4: errSecInternalComponent" >&2; exit 1; fi ;;
esac
S
tool plutil <<'P'
#!/bin/sh
case "$2" in CFBundleIdentifier) cat "$DATA/id" ;; *) cat "$DATA/version" ;; esac
P
tool go <<'G'
#!/usr/bin/env bash
# "go build -o FILE PACKAGE" makes the NSGo command.
cat > "$3" <<'N'
#!/usr/bin/env bash
set -eu
echo "nsgo $*" >> "$DATA/calls"
echo "${NSGO_NOTARY_KEY:-} ${NSGO_NOTARY_KEY_ID:-} ${NSGO_NOTARY_ISSUER:-}" > "$DATA/notary"
[[ "$1" == build ]] || exit 0
if [[ -s "$DATA/broken" ]]; then sed -i.old 1d "$DATA/broken"; exit 1; fi
while (( $# > 1 )); do if [[ "$1" == -version ]]; then version=$2; fi; shift; done
app=$1
mkdir -p "$app/dist/Kaji-$version-macos_arm64/Kaji.app/Contents/MacOS" "$app/dist/releases"
echo "$version" > "$DATA/version"
case "$app" in */ade) name=kaji; echo dev.yldm.kaji ;; *) name=kaji-studio; echo ai.yldm.kaji.studio ;; esac > "$DATA/id"
echo dmg > "$app/dist/releases/$name-$version-macos-arm64.dmg"
echo list > "$app/dist/releases/nsgo-update.yaml"
N
chmod +x "$3"
G
tool gh <<'G'
#!/usr/bin/env bash
case "$1 $2" in
  'api repos/yldm-ai/kaji/releases/latest') echo "$LATEST" ;;
  'api repos/yldm-ai/kaji/releases?per_page=30') printf '%s\n' ${TRIALS:-} ;;
  'release view')
    if [[ "$*" == *assets* ]]; then cat "$DATA/images" 2>/dev/null; exit; fi
    if [[ "$3" == *-feed ]]; then [[ -f "$DATA/feed" ]]; else cat "$DATA/draft"; fi ;;
  *)
    # Each line of the file refuses one command that holds it.
    if [[ -s "$DATA/refused" && "$*" == *"$(sed -n 1p "$DATA/refused")"* ]]; then sed -i.old 1d "$DATA/refused"; exit 1; fi
    echo "gh $1 $2 $3 $(printf '%s\n' "${@:4}" | grep -E '^apps/|\.dmg$|^--(prerelease|draft|draft=false|latest=false)$' | sed 's|.*/||' | paste -sd' ' -)" >> "$DATA/calls"
    # An upload that breaks off leaves the draft behind.
    case "$* " in
      'release create '*' --draft '*) echo true > "$DATA/draft"; if [[ -s "$DATA/broken-off" ]]; then rm "$DATA/broken-off"; exit 1; fi ;;
      'release delete '*) rm "$DATA/draft" ;;
      'release edit '*' --draft=false '*) echo false > "$DATA/draft" ;;
    esac
    ;;
esac
G

export SIGNED_BY=LXCL4Z68GU LATEST=v0.2.4.114 BEHIND=v0.2.4.114
unset KAJI_NOTARY_PROFILE NSGO_APP_STORE_KEY NSGO_APP_STORE_KEY_ID NSGO_APP_STORE_ISSUER
export NSGO_UPDATES_KEY=key NSGO_NOTARY_KEY=k NSGO_NOTARY_KEY_ID=i NSGO_NOTARY_ISSUER=s
good='  2) 2222222222222222222222222222222222222222 "Developer ID Application: Us (LXCL4Z68GU)"'
cat > "$dir/identities" <<I
  1) 1111111111111111111111111111111111111111 "Developer ID Application: Others (OTHER67890)"
$good
  3) 3333333333333333333333333333333333333333 "Apple Development: Us (LXCL4Z68GU)"
I
refused() {
  local want=$1
  shift
  if "$@" > "$dir/out" 2>&1; then echo "not refused: $want" >&2; exit 1; fi
  if ! grep -qF "$want" "$dir/out"; then echo "refused without \"$want\":" >&2; cat "$dir/out" >&2; exit 1; fi
}
has() { if ! grep -qF -- "$1" "$dir/calls"; then echo "missing: $1" >&2; cat "$dir/calls" >&2; exit 1; fi; }
hasnt() { if grep -qF -- "$1" "$dir/calls"; then echo "unwanted: $1" >&2; cat "$dir/calls" >&2; exit 1; fi; }
build=.github/scripts/build-client.sh
publish=.github/scripts/publish-client.sh

$build --check
NSGO_NOTARY_KEY='' KAJI_NOTARY_PROFILE=kaji $build --check

# Without variables the notary gets the key in Apple's folder and the issuer in the keychain.
notary=(env -u NSGO_NOTARY_KEY -u NSGO_NOTARY_KEY_ID -u NSGO_NOTARY_ISSUER)
keys=$HOME/.appstoreconnect/private_keys
notarized() { if [[ "$(cat "$dir/notary")" != "$1" ]]; then echo "the notary got \"$(cat "$dir/notary")\", not \"$1\"" >&2; exit 1; fi; }
refused "Apple's notary needs KAJI_NOTARY_PROFILE" "${notary[@]}" $build --check
mkdir -p "$keys"
echo key > "$keys/AuthKey_AAA111.p8"
refused 'needs the issuer of the key AAA111' "${notary[@]}" $build --check
echo keychain-issuer > "$dir/issuer"
"${notary[@]}" $build studio 0.1.1.100 > "$dir/out" 2>&1 || { cat "$dir/out" >&2; exit 1; }
notarized "$keys/AuthKey_AAA111.p8 AAA111 keychain-issuer"
echo key > "$keys/AuthKey_BBB222.p8"
refused 'has several keys' "${notary[@]}" $build --check
refused 'AuthKey_CCC333.p8' "${notary[@]}" NSGO_NOTARY_KEY_ID=CCC333 $build --check
"${notary[@]}" NSGO_NOTARY_KEY_ID=BBB222 $build studio 0.1.1.100 > "$dir/out" 2>&1 || { cat "$dir/out" >&2; exit 1; }
notarized "$keys/AuthKey_BBB222.p8 BBB222 keychain-issuer"
"${notary[@]}" NSGO_APP_STORE_KEY=a NSGO_APP_STORE_KEY_ID=b NSGO_APP_STORE_ISSUER=c $build studio 0.1.1.100 > "$dir/out" 2>&1 || { cat "$dir/out" >&2; exit 1; }
notarized 'a b c'
refused 'needs the ID of the key' "${notary[@]}" NSGO_NOTARY_KEY=/some/key.p8 $build --check
$build studio 0.1.1.100 > "$dir/out" 2>&1 || { cat "$dir/out" >&2; exit 1; }
notarized 'k i s'

refused 'the keychain has the key for updates' env NSGO_UPDATES_KEY= $build --check
echo key > "$dir/keychain"
NSGO_UPDATES_KEY='' $build --check
rm "$dir/keychain"
cp "$dir/identities" "$dir/all"
grep -vF "$good" "$dir/all" > "$dir/identities"
refused 'certificate of the team LXCL4Z68GU' $build --check
cp "$dir/all" "$dir/identities"
# A session that sees the certificate and cannot use its key, which would also find no issuer.
touch "$dir/locked"
refused 'does not let this session sign with the certificate of the team LXCL4Z68GU (errSecInternalComponent)' "${notary[@]}" $build --check
rm "$dir/locked"

# The desktop app: the certificate of the right team, all targets, the number of the daemon, and another try for the notary.
: > "$dir/calls"
echo once > "$dir/broken"
$build ade 0.2.4.113 > "$dir/out" 2>&1 || { cat "$dir/out" >&2; exit 1; }
has '-sign 2222222222222222222222222222222222222222 '
has '-target macos_arm64,linux_x64,linux_arm64 '
has "server.Version=0.2.4.113 -X github.com/yldm-ai/kaji/packages/daemon/server.Channel=release -X github.com/yldm-ai/kaji/packages/daemon/server.Commit=$commit"
has 'carry-desktop macos_arm64,linux_x64,linux_arm64 apps/ade/dist/releases'
has 'xcrun stapler validate apps/ade/dist/releases/kaji-0.2.4.113-macos-arm64.dmg'
[[ "$(grep -c 'nsgo build' "$dir/calls")" == 2 ]]
: > "$dir/calls"
$publish ade 0.2.4.113
has 'attach apps/ade/dist/releases v0.2.4.113'
has 'attach apps/ade/dist/releases v0.2.4.114'
: > "$dir/calls"
BEHIND='' $publish ade 0.2.4.113
hasnt 'v0.2.4.114'
# A later version in its trial becomes the latest release with the app that it has by then.
: > "$dir/calls"
BEHIND='' TRIALS='studio-feed v0.2.4.112 v0.2.4.113 v0.2.4.115' $publish ade 0.2.4.113
has 'attach apps/ade/dist/releases v0.2.4.115'
[[ "$(grep -c attach "$dir/calls")" == 2 ]]

# Another client carries the daemon of the release. Its release is ready before its feed offers the version, and gets its tag after that.
: > "$dir/calls"
KAJI_NOTARY_PROFILE=kaji $build studio 0.1.1.100 > "$dir/out" 2>&1 || { cat "$dir/out" >&2; exit 1; }
has '-notarize kaji -target macos_arm64 -ldflags -X github.com/yldm-ai/kaji/apps/internal/system/localdaemon.backendVersion=0.2.4.113'
hasnt 'linux'
: > "$dir/calls"
printf 'release create studio-v\nrelease upload\nrelease edit\n' > "$dir/refused"
$publish studio 0.1.1.100
diff - "$dir/calls" <<'C'
gh release create studio-feed --prerelease --latest=false
gh release create studio-v0.1.1.100 --draft --latest=false kaji-studio-0.1.1.100-macos-arm64.dmg nsgo-update.yaml
gh release upload studio-feed kaji-studio-0.1.1.100-macos-arm64.dmg
gh release upload studio-feed nsgo-update.yaml
gh release edit studio-v0.1.1.100 --draft=false --latest=false
C
touch "$dir/feed"
rm "$dir/draft"
: > "$dir/calls"
$publish studio 0.1.1.100
hasnt 'create studio-feed'
# A feed offers no version whose release GitHub refuses.
rm "$dir/draft"
: > "$dir/calls"
for _ in 1 2 3 4; do echo 'release create studio-v'; done > "$dir/refused"
if $publish studio 0.1.1.100; then echo 'published without a release' >&2; exit 1; fi
hasnt 'upload studio-feed'
# A draft that did not get all its files makes way for a whole one.
: > "$dir/calls"
echo once > "$dir/broken-off"
$publish studio 0.1.1.100
[[ "$(grep -c 'create studio-v' "$dir/calls")" == 2 && "$(grep -c 'delete studio-v' "$dir/calls")" == 1 ]]
# A version that another computer published meanwhile keeps its files.
: > "$dir/calls"
refused 'studio-v0.1.1.100 is already out' $publish studio 0.1.1.100
hasnt 'studio-feed'
# A feed that did not get its list leaves the commit without a tag, so that the next run publishes it.
rm "$dir/draft"
: > "$dir/calls"
for _ in 1 2 3 4; do echo 'studio-feed apps/studio/dist/releases/nsgo-update.yaml'; done > "$dir/refused"
if $publish studio 0.1.1.100; then echo 'published without a list in the feed' >&2; exit 1; fi
hasnt 'edit studio-v'
$publish studio 0.1.1.100
has 'edit studio-v0.1.1.100 --draft=false --latest=false'
# The feed keeps the newest five images. One that GitHub does not delete does not fail the release.
rm "$dir/draft"
: > "$dir/calls"
{ echo nsgo-update.yaml; printf 'kaji-studio-0.1.%s-macos-arm64.dmg\n' 0.100 0.99 0.101 1.100 0.102 0.103 0.104; } > "$dir/images"
$publish studio 0.1.1.100
[[ "$(grep 'release delete-asset' "$dir/calls")" == 'gh release delete-asset studio-feed kaji-studio-0.1.0.100-macos-arm64.dmg
gh release delete-asset studio-feed kaji-studio-0.1.0.99-macos-arm64.dmg' ]]
rm "$dir/draft"
echo 'release delete-asset' > "$dir/refused"
$publish studio 0.1.1.100 2> "$dir/out"
grep -qF 'studio-feed still has kaji-studio-0.1.0.100-macos-arm64.dmg' "$dir/out"

SIGNED_BY=OTHER67890 refused 'is not signed by the team LXCL4Z68GU' $build studio 0.1.1.100
printf 'a\nb\nc\n' > "$dir/broken"
refused 'starts again in 300 seconds' $build studio 0.1.1.100
