# Agent Note: The NSGo main of 28 December

Status: implemented

## Problem

NSGo fixed faults that Kaji shows after #1334 moved to its main: pictures in a terminal went to the wrong place after a scroll, and a document could open at its first page instead of the one where the reader left it, when its view was still being built.

## Decision

All five modules use NSGo afe342805, 23 commits after the one of #1334, and the app uses nsgo-office 7193b88ae.

- The daemon mirrors terminals with NSGo's emulator, so their pictures stay in place after a scroll.
- A document opens at the page asked for while its view is still being built (nsgo-office#5).
- On Windows a screen reader can read and press an alert, on Linux a sound server that does not answer no longer holds the app up, and on Linux and Windows a selection in a zoomed view takes the text under the pointer.
- NSGo's tests end pending transitions before a step and pass over views that no touch reaches, which Kaji's scenarios depend on.

NSGo named this commit 0.8.0 and then stopped the release before its tag, so the modules name the commit.

## Alternatives considered

- **Waiting for the open pull requests of NSGo**: ten that Kaji can use are still in its queue. They come with a later move.
- **Raising the other NSGo modules too**: they have only small changes since #1334, and each would have to be looked at on its own.

## Consequences

- `TestDesktopFindInMarkdown` stays red until nsgo-dev/nsgo#6613 is in a version Kaji uses.
