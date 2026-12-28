# Agent Note: New events pass a standing backlog

Status: implemented

## Problem

A manager was reported to get control events about 25 hours late, although [questions pass the backlog](2026-12-27-questions-pass-the-backlog.md) was released. Measured with 0.2.1.189 between two daemons on one computer, an event is with the receiver after 1 to 12 ms and at the output of `kaji control follow` within 250 ms. The same build is a day late once a day of warnings waits:

- Warnings and errors never expire, and of the same [severity](../feature/2026-12-27-events-have-a-severity.md) the oldest went first. A reader that takes as long for an event as it takes until the next one happens stays behind by the same time forever. A new question also came after every old error.
- `kaji control follow` wrote ahead into its pipe, which holds 64 KB, or about a hundred events. What it chose first came after all of these.
- An update replaces the daemon only. A `kaji control follow` that runs for days keeps the rules of the build it was started with.

This does not explain the report. On its hosts, 3041 events had taken 0.02 s to the receiver in the middle and 1693 s at most, and no `kaji control follow` was found running. Most likely, which is not proven, somebody read the file of a receiver that the control had moved away from: see [one control computer](../architecture/2026-12-27-one-control-computer.md). This note is about a lag that the reproduction shows and that a slow reader would meet.

## Decision

- **Important events that are over 30 minutes old (`protocol.StaleEventAge`) go after the important ones that are not**, in the sender and in the reader (`mostUrgent`). Within each group the severity decides. Nothing is left out or summed up: the old ones follow as soon as nothing new waits.
- **In the reader, new events below `warning` take turns with the old important ones** (`Follower.choose`). They expire after 30 minutes and would do so behind a long backlog. The sender has a lane of its own for them.
- **The reader chooses the next event when its output took the last** (`Follower.Await`, `Unread`). Linux tells the writer how much a pipe still holds. A pipe that nobody reads any more counts as empty, so that the write fails as before.
- **`kaji control follow` goes on in the build of the daemon** of its home. It looks for one every minute, also between two events of a backlog, and replaces itself after it saved its cursor.

## Alternatives considered

- **The newest first**: the simplest rule. A burst of new warnings would be told backwards, and the end of a wait before its beginning.
- **All new events before all old ones**: one rule for both. The steady `debug` events of a busy fleet could then hold back an old error forever.
- **Sum up old warnings**: the backlog would be gone at once. Important events are never to be lost to noise control.
- **A smaller pipe (`F_SETPIPE_SZ`)**: no waiting. The least is a page, which is still several events, and it needs Linux as well.
- **Replace the receiver too**: it would run the new build as well. Its unit names the file of a build, which is removed once nothing runs from it, and the receiver takes a millisecond.

## Consequences

- An old error comes after a new warning. Its `time` tells that it is old.
- While more new important events arrive than the reader takes, the old ones wait. They stay in the file, and the cursor remembers them.
- A follower with another home than the daemon's, or without a daemon beside it, has to be restarted after an update, and so has one that is older than this change.
- The receiver keeps its build until it is restarted.
- On macOS and Windows the pipe is written ahead as before.

## Verification

`standing_backlog_test.go` in `packages/daemon/eventhooks` has a reader and a sender that are a day behind, `unread_linux_test.go` a pipe with and without a reader, and `control_follow_test.go` in `apps/cli/internal/sessioncmd` a change of the build within a backlog. With 600 warnings and errors of 25 hours and a reader that takes 50 ms for each, a question of a linked daemon was at the reader after 12 s before and 0.1 s now, and all events arrived.
