# Agent Note: Done on every device

Status: implemented

## Problem

"Done" was kept by the app. A workspace marked as done on the desk still asked for attention on the phone, and a new install knew of none.

## Decision

- The daemon that owns the workspace keeps the mark, as `Workspace.DoneMark`, and tells every client when it changes (`workspace.done.set.request`). Setting it needs the right to write.
- The mark stays what it was: a sum of where each session of the workspace stands. A client shows the workspace as done while its sessions are still there, so new work takes the mark away by itself and the daemon has nothing to watch.
- The client makes the sum. The daemon checks only its form: a sum that is out of date marks nothing, and the app leaves out a voice session that the daemon would count.
- `protocol.DoneStamp` now makes the sum, and a test holds one of them fixed, since saved marks and other devices compare it.
- Saving the mark keeps the time of the last change. Lists put workspaces in order by it, and nothing happened in this one.
- The row changes at once. Until the host answers, the app keeps the mark where it kept them all before. A mark made without a connection waits there and goes out with the next one.
- The marks an app had before go the same way, at the first connection. Those on workspaces that went on since are forgotten.
- Marks go out one after the other, so Undo cannot arrive before what it takes back.

## Alternatives considered

- A plain "done" flag that the daemon takes away when a session goes on: every place that starts work would have to know about it, and a mark set on a phone that has not heard of new work yet would hide that work.
- The time of marking instead of a sum: clocks of devices differ, and a session is saved later than its last turn for other reasons.

## Consequences

- The fields of `DonePosition` are part of what is saved. Changing one takes every mark away.
- When a workspace is taken back on one device while another holds an old mark that it has not handed over yet, that mark comes back once.
- Each change of any workspace now looks through the marks again, as each change of a session did before.

## Verification

`TestHostKeepsTheDoneMark`, `TestRefusedDoneMarkGoesAway`, `TestReaderCannotMarkDone` and `TestOldDoneMarksAreCarriedOver` in the app, `TestDoneMarkReachesEveryDevice` in the daemon, `TestDoneStampStaysTheSame` in the protocol. The scenario of the sidebar's status list looks at the mark in the daemon after "e" and after Undo.
