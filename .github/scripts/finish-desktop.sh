#!/usr/bin/env bash
# Completes the install scripts NSGo wrote for a build of the desktop app, before a release takes the files.
#
#   finish-desktop.sh FOLDER
#
# install.sh gets install-on-servers.sh in front, which NSGo's does not know: it installs a desktop app, and Kaji on a server is a command. install.ps1, which NSGo writes on every build, goes, as Kaji has no Windows app.
set -euo pipefail
folder=$1
here=$(cd "$(dirname "$0")" && pwd)
rm -f "$folder/install.ps1"
if grep -q '^# Installs Kaji\. finish-desktop\.sh' "$folder/install.sh"; then exit; fi
{ cat "$here/install-on-servers.sh"; sed 1d "$folder/install.sh"; } > "$folder/install.sh.part"
chmod 755 "$folder/install.sh.part"
mv "$folder/install.sh.part" "$folder/install.sh"
