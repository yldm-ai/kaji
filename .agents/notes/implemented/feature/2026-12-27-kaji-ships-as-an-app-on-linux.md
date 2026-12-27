# Agent Note: Kaji and Kaji Studio are apps for Linux

Status: implemented

## Problem

A release had the desktop app for macOS only. NSGo builds the app for Linux as well, but three things of the release pipeline knew nothing of it: the files a release takes over from the one before, the signed list of updates, and `install.sh`, which on a Linux server would have installed a desktop app.

## Decision

- Kaji and Kaji Studio are released for `macos_arm64`, `linux_x64` and `linux_arm64` together, or not at all. NSGo writes one signed `nsgo-update.yaml` for the targets of one build. A list of macOS alone would replace it, and the Linux apps would find no update any more. `carry-desktop.sh` and `backend-release.yml` refuse anything between.
- The Linux packages may come from another computer, which needs no key: `nsgo sign updates` adds what its unsigned list names to the one of the Mac and signs it. The key stays on the Mac, and so does the certificate of Apple.
- Each Linux target has a `.deb` and an AppImage. An installed copy takes the kind it came as from the list. NSGo can write a package for Arch as well (`linux.packages`), but each package is about 200 MB that every release downloads and uploads again, and the AppImage runs on Arch too.
- A release that builds no app carries the Linux files as it carries those of macOS. `carry-desktop.sh` then compares every package the signed list names with its SHA-256, and stops the release when one is missing or another file. It does the same for a release that did build the app.
- `install.sh` is that of NSGo with `install-on-linux.sh` in front, which `finish-desktop.sh` puts there after the build. A Linux computer has a desktop when a session file of X11 or Wayland is installed, or when a display is set that is not of an SSH connection. Without one the script installs only `kaji-cli`, of the latest release and checked against the signed list of commands. `KAJI_INSTALL` decides otherwise. A desktop that does not use Debian packages gets the AppImage in `~/Applications`, where the app can replace it, with its entry in the menu.

## Alternatives considered

- **Name the packages in the list with the full address of the release that built them**, so that nothing has to be carried: the website and the script read `releases/latest/download/`, and copies of the app from before read their appcast there, so the files would have to be carried all the same.
- **Release Linux on a day of its own**, with `nsgo sign feed` to join the lists: a release would then have packages of two versions under one tag, and a mistake would only show on the computers of users.
- **Let the script ask whether a server is meant**: it runs behind a pipe, without a terminal to ask on.

## Consequences

- A release that builds the app needs more time and space, and each release after it holds the Linux files too.
- AppImageUpdate finds Kaji through the latest release. It is turned off for Kaji Studio, whose releases are never the latest of the repository. The updates in the app work for both.
- Nothing removes an AppImage and its menu entry but the user.

## Verification

`carry-desktop_test.sh` carries from a release without Linux files, with them, with a missing one and with a wrong one. `TestRelease` in `packages/daemon/rollout` does it through `kaji rollout`. `finish-desktop_test.sh` runs the finished script as a Mac, a Linux desktop with and without Debian packages, and a server. The workflows run only for a release.
