#!/usr/bin/env bash
# Runs release-desktop.sh with stand-ins for GitHub, the packager and Apple's tools, on a repository of its own.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 LOG=$dir/log
scripts=$dir/clone/.github/scripts
mkdir -p "$dir/bin" "$dir/work" "$scripts"
cp "$here"/{release-desktop,build-client,publish-client}.sh "$scripts/"

stand_in() { { echo '#!/usr/bin/env bash'; cat; } > "$1"; chmod 755 "$1"; }
stand_in "$scripts/clients-passed.sh" <<< 'exit 1'
stand_in "$scripts/finish-desktop.sh" <<< ':'
stand_in "$scripts/carry-desktop.sh" <<< ':'
stand_in "$scripts/attach-desktop.sh" <<'ATTACH'
if [[ "$1" == --behind ]]; then echo v0.2.4.8; else echo "attach $2" >> "$LOG"; fi
ATTACH
stand_in "$scripts/test-clients.sh" <<'TESTS'
echo "test $1 ${NSGO_NOTARY_KEY:-no key}" >> "$LOG"
[[ "$1" != "${FAILS:-}" ]]
TESTS
stand_in "$dir/bin/gh" <<'GH'
case "$*" in
  *releases/tags/*assets*) echo "${ASSET:-kaji-0.2.2.1-macos-arm64.dmg}" ;;
  *releases/tags/*prerelease*) echo "${CANARY:-false}" ;;
  *releases/latest*) echo v0.2.4.8 ;;
esac
GH
# The packager that go builds writes down what it was asked for.
stand_in "$dir/bin/go" <<'GO'
cat > "$3" <<'NSGO'
#!/usr/bin/env bash
[[ "$1" == build ]] || exit 0
echo "build $5 $7 $NSGO_UPDATES_KEY" >> "$LOG"
mkdir -p "apps/ade/dist/Kaji-$5-macos_arm64/Kaji.app" apps/ade/dist/releases
echo dmg > "apps/ade/dist/releases/kaji-$5-macos-arm64.dmg"
echo list > apps/ade/dist/releases/nsgo-update.yaml
NSGO
chmod 755 "$3"
GO
stand_in "$dir/bin/security" <<'SECURITY'
if [[ "$1" == find-identity ]]; then
  echo '  1) AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA "Developer ID Application: Somebody Else (ZZZZZZZZZZ)"'
  echo '  2) BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB "Developer ID Application: YLDM Co., Ltd. (LXCL4Z68GU)"'
else echo updates; fi
SECURITY
stand_in "$dir/bin/codesign" <<'CODESIGN'
echo "TeamIdentifier=LXCL4Z68GU" >&2
CODESIGN
stand_in "$dir/bin/plutil" <<'PLUTIL'
if [[ "$2" == CFBundleIdentifier ]]; then echo dev.yldm.kaji; else echo "${SAYS:-0.2.4.7}"; fi
PLUTIL
stand_in "$dir/bin/xcrun" <<< ':'
stand_in "$dir/bin/uname" <<< 'echo Darwin'
stand_in "$dir/bin/spctl" <<< ':'

git -c init.defaultBranch=main init -q "$dir/clone"
git -C "$dir/clone" add .
git -C "$dir/clone" -c user.name=Test -c user.email=test@example.invalid commit -qm first
git -C "$dir/clone" tag v0.2.4.7
git clone -q --bare "$dir/clone" "$dir/origin"
git -C "$dir/clone" remote add origin "$dir/origin"

run() {
  : > "$LOG"
  env "$@" PATH="$dir/bin:$PATH" WORK="$dir/work" NSGO_UPDATES_KEY='' NSGO_NOTARY_KEY=k NSGO_NOTARY_KEY_ID=i NSGO_NOTARY_ISSUER=s SENTRY_DSN='' \
    "$scripts/release-desktop.sh" v0.2.4.7 > "$dir/out" 2>&1
}
fails() {
  if run "$@" || grep attach "$LOG"; then
    echo "It published with $*." >&2
    cat "$dir/out" >&2
    exit 1
  fi
}

run A=1 || { cat "$dir/out" >&2; exit 1; }
sort "$LOG" | diff - <(printf '%s\n' 'attach v0.2.4.7' 'attach v0.2.4.8' 'build 0.2.4.7 BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB updates' 'test ade no key' 'test shared no key')
fails FAILS=ade
fails FAILS=shared
fails CANARY=true
fails SAYS=0.2.4.6
run ASSET=kaji-0.2.4.7-macos-arm64.dmg
[[ ! -s "$LOG" ]]
# Nothing is left of any of them.
[[ -z "$(ls -A "$dir/work")" && "$(git -C "$dir/clone" worktree list | wc -l)" -eq 1 ]]
echo ok
