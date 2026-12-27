# Agent Note: The Studio button says where to get Kaji Studio

Status: implemented

## Problem

The 3D world left Kaji for an app of its own, Kaji Studio. On a computer without it the Studio button only said that it could not be opened, and nobody who updates Kaji has it.

## Decision

- When nothing opens `kaji-studio://`, a dialog says that Kaji Studio is an app of its own, and its button opens the page with the files: the GitHub release `studio-feed`, which gathers them for every system.
- The Studio button asks the system each time, so it opens Kaji Studio as soon as it is installed, without a restart of Kaji.
- "What's new" says it among the highlights, in place of the end of the Windows releases, which nobody who receives this version is affected by; that line stands further down.

## Alternatives considered

- **Downloading it from the dialog**: comes next. It needs an installer of another app from NSGo's updater (nsgo-dev/nsgo#6533), and this version does not wait for that.

## Consequences

- The user picks the file for the computer on the page.

## Verification

`TestStudioMissing` presses the button without Kaji Studio, opens the page, and presses it again once it is installed.
