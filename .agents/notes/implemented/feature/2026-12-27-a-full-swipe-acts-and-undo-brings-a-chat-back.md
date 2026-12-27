# Agent Note: A full swipe acts, and Undo brings a chat back

Status: implemented

## Problem

A row of the phone's lists only revealed its buttons, so putting away several workspaces took a swipe and a tap each. Archiving a chat had no Undo, unlike archiving a workspace, and dropped at once what was written in its message box.

## Decision

- A swipe past half of a row runs its first action when the finger lifts, with the platform's tick once it would. Only what Undo takes back does this: Archive in the list of workspaces, which stands at the edge now, and Done in the Control list.
- Stop, Later, Pin and Restore wait for a tap. A slanted scroll must not end work.
- Archive still asks first when the workspace has changes that could be lost.
- The toast of an archived chat offers Undo for as long as that of a workspace, also with the shortcut that takes back the last archive. The draft and the read mark go only once the toast has closed.
- The daemon archives at once and Undo restores, so another device sees the truth in between and nothing is left undone when the app closes early.

## Alternatives considered

- Telling the daemon only after the toast has closed: an app that is closed in time would never archive.
- `FullSwipeTrailing` of `base.SwipeActions`: it would let a full swipe run Stop, which is the first action of a row at work.

## Consequences

- A goal that ran stays paused after Undo, and requests the agent had open are closed, as after taking a chat out of the archive by hand.

## Verification

- `TestUndoBringsAnArchivedSessionBack`, `TestControlFullSwipe` and `TestPhoneSpacesFullSwipeArchives`.
