#!/bin/sh
# Rebuilds the product images in src/assets/shots.
#
#   scripts/shots.sh            the app images, captured from TestKajiSiteShots on macOS, and the Skyport ones
#   scripts/shots.sh --skyport  only the Skyport images, from docs/images/skyport
#
# Needs cwebp (brew install webp), and for the app images a built CLI, make cli, and a Mac somebody is logged in to: the test opens a window.
set -eu
site=$(cd "$(dirname "$0")/.." && pwd)
root=$(cd "$site/../.." && pwd)
out="$site/src/assets/shots"
mkdir -p "$out"

convert() { # source, name, width, and the options of cwebp that crop
  cwebp -quiet -q 82 -m 6 -sharp_yuv -resize "$3" 0 ${4:-} "$1" -o "$out/$2.webp"
  cwebp -quiet -q 80 -m 6 -sharp_yuv -resize "$(($3 / 2))" 0 ${4:-} "$1" -o "$out/$2-small.webp"
}

phone() { # source, name, and the options of cwebp that crop the part shown on a phone, at its own size
  cwebp -quiet -q 80 -m 6 -sharp_yuv $3 "$1" -o "$out/$2-phone.webp"
}

convert "$root"/docs/images/skyport/gate-*.webp gate 2400
convert "$root"/docs/images/skyport/waterfront.webp waterfront 2000
convert "$root"/docs/images/skyport/guild-*.webp guild 1600
convert "$root"/docs/images/skyport/atlas-*.webp atlas 1600
[ "${1:-}" != --skyport ] || exit 0

cd "$root/apps/ade"
KAJI_CLI_PATH="$root/bin/kaji" go tool nsgo test -target macos -timeout 12m -env KAJI_SITE_SHOTS=1 -run '^TestKajiSiteShots$' .
shots=.nsgo/test/screenshots/macos/site
convert $shots/crew.png hero 2400
phone $shots/crew.png hero "-crop 632 94 826 1366"
# The others are cut down to the part that matters, so that its text can be read at the size it is shown.
convert $shots/hero.png ask 1560 "-crop 670 190 1560 900"
phone $shots/review.png ask "-crop 632 94 826 1080"
convert $shots/crew.png crew 826 "-crop 1460 94 826 1030"
convert $shots/review.png review 1652 "-crop 632 94 1652 1080"
phone $shots/review.png review "-crop 1458 94 826 1080"
convert $shots/control.png control 1652 "-crop 632 1140 1652 640"
phone $shots/crew.png control "-crop 656 1108 780 346"
convert $shots/board.png board 2200 "-crop 656 572 2200 850"
phone $shots/board.png board "-crop 1212 646 1092 640"
