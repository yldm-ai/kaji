# Agent Note: The pipe on macOS holds one event

Status: implemented

## Problem

A manager was reported to get old events over 20 hours late, one by one, after [old events are not replayed](2026-12-30-old-events-are-not-replayed.md) and [a late question is checked before it is told](2026-12-31-a-late-question-is-checked-before-it-is-told.md) were released.

The control computer is a Mac. Its receiver file has 28,000 events of five days: since 29 December no single event came more than 20 minutes after it happened. So the delay is behind the receiver.

`kaji control follow` decides what is too old and what goes first at the moment it writes. Only on Linux did it wait until the reader took the last event ([new events pass a standing backlog](2026-12-28-new-events-pass-a-standing-backlog.md)). On macOS `Unread` was always 0, so the command filled the pipe, which holds 64 KB: about 80 events of the median size there. A reader that works a quarter of an hour on each is then 20 hours behind, gets every one of them as it was, and a new question comes after all.

How the manager in the report reads is not known: no reader of the file or of the command was running on the control computer during this work.

## Decision

`Unread` on macOS is the size that `fstat` gives for the writing end of the pipe. It is what the pipe holds, and 0 once the reader is gone, so that the next write tells of the broken pipe. The command therefore has at most one event in the pipe, on macOS as on Linux.

## Alternatives considered

- **`FIONREAD` on the writing end, as on Linux**: one file for both systems. On macOS it counts what that end could read, which is always 0.
- **`proc_pidfdinfo`**: gives the same number. It needs a call that `golang.org/x/sys` does not have.
- **Have the reader confirm each event**: would also cover `ssh` and programs that read ahead. Every reader would have to be changed.
- **Cut old events out of the file of the receiver**: helps a program that reads the file itself. The file is the record that the cursors of other readers point into.

## Consequences

- A slow reader is behind by the one event it works on. What got over 30 minutes old meanwhile comes as one `events.backlog`.
- Errors of the last 30 minutes still go before a question, which is a warning.
- A program that reads the file itself, that queues the lines, or that runs the command through `ssh` still has events ahead that nothing sorts again. `docs/control-center.md` says so.
- On Windows the pipe is written ahead as before.

## Verification

`TestFollowKeepsTheBacklogOutOfThePipe` in `apps/cli/internal/sessioncmd` has a reader that holds one event while 49 get too old and a question arrives. `unread_test.go` in `packages/daemon/automation/eventhooks` covers a pipe with and without a reader. Both run on macOS and Linux, and failed on macOS before.

On a Mac, with the processes of `kaji control receive` and `kaji control follow`, 100 errors that got too old after 22 seconds, a question 3 seconds before that, and a reader that takes 0.5 seconds for each event: release 0.2.6.100 told all 100 one by one, 64 of them too old, and the question last, after 35.6 seconds. With the change 37 came one by one, the question after 3.7 seconds and the other 63 as one summary.
