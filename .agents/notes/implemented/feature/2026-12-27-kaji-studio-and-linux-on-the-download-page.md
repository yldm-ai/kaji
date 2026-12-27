# Agent Note: Kaji Studio and Linux on the download page

Status: implemented

## Problem

The website offers the desktop app for macOS alone and says that Linux has none. Kaji Studio, an app of its own since the 3D world left Kaji, is nowhere on it.

## Decision

- Linux has the packages of the release: a Debian package and an AppImage, for x86 and ARM. The card names what they need.
- Kaji Studio has a section of its own with the same files for each system. They come from its own release, `studio-feed`, which keeps its address and gathers several versions, so the page takes the newest of each kind.
- A release that lacks a file does not show it. While GitHub has not answered, each button leads to the page of the release.
- One command, `install.sh`, installs Kaji on macOS and Linux. The background service alone stays for a Linux computer without a desktop.

## Alternatives considered

- Fixed links to the newest files: the names carry the version, so a link would have to be changed with each release.
- Choosing the package for the visitor's processor: a browser on Linux does not say reliably which one it is.

## Consequences

The page can go live once the latest release has the Linux packages and `studio-feed` has files.

## Verification

Tests cover which file is chosen for each kind, that checksums and update data are not taken for one, and the texts of all three languages.
