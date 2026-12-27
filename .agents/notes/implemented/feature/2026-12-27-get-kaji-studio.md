# Agent Note: The Studio button gets Kaji Studio

Status: implemented

## Problem

The 3D world left Kaji for an app of its own, Kaji Studio, which there is for macOS only. On a Mac without it the Studio button leads to a page with its files.

## Decision

- **The button offers it**: when nothing opens `kaji-studio://`, a small dialog has one button, which downloads Kaji Studio and opens its installer. The same dialog and the Studio button then open it, without a restart of Kaji.
- **The file comes from Studio's own signed update list** (`studio-feed`), read with `component.App` of NSGo: the newest release for this Mac's processor, its signature, size and SHA-256 checked as the updater does. The app in the disk image must also carry the signature of our team and the ID of Kaji Studio before the image opens, and the image keeps the mark of a download, so that Gatekeeper looks at the app, too. Kaji and Kaji Studio are signed with one key, which Kaji reads from its `nsgo.yaml`.
- **macOS only**: the package has no code for other systems, which show no way into Kaji Studio.
- **When it cannot be had**, because there is no release for the computer or no connection, the dialog says so and has a button for the download page.

## Alternatives considered

- **Opening the download page alone**: less code, but the user has to pick a file for the processor and find it again.
- **Copying the app into Applications unasked**: the updater can replace an app it runs as; a first installation is the user's to confirm.

## Consequences

- For a Mac with an Intel processor there is no release, and the dialog says so.
- The disk image lies in `downloads/studio` in the Kaji home until Kaji Studio opens for the first time.

## Verification

Tests cover a feed that is not there, an app that is not Kaji Studio, and the dialog from a failed download to the opened app. NSGo's tests cover the signature and the checks of the download.
