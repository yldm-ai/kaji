# Agent Note: Documents open at their page

Status: implemented

## Problem

A document could open at its first page instead of the one where the reader left it, when its view was still being built. The viewers of nsgo-office dropped the page asked for before their first effect had run.

The scenario `TestKajiOpenAttention` sometimes looked for a group of the sidebar before the sidebar had drawn it.

## Decision

- The app uses nsgo-office 7193b88ae, which keeps the page asked for (nsgo-office#5).
- The scenario waits until the app has settled before it looks for the group.
- The release notes also name the pictures of a terminal that stay in place after a scroll. That repair came to Kaji with the newer NSGo of #1404, which had no line of its own.

## Alternatives considered

- **Asking for the page once more after the view is built**: every place that opens a document would need it, and the fault is in the viewer.

## Consequences

- `TestDesktopFindInMarkdown` stays red until nsgo-dev/nsgo#6613 is in a version Kaji uses.
