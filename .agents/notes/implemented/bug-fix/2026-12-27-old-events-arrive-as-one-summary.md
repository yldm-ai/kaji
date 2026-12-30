# Agent Note: Old events arrive as one summary, and a reader has a cursor

Status: implemented

## Problem

A manager was told of events from 02:xx in the night hours later, some of them more than once. The file of its [receiver](../feature/2026-12-27-a-receiver-that-keeps-each-event-once.md) did not show that: 2267 events, no ID twice, half of them within 10 ms and the slowest after 290 s, which was a `session.progress` held back on purpose. They came late and again between the file and the manager, where Kaji had nothing: whoever read the file had to remember a position and judge the age alone.

The sender could cause the same by itself. It kept [each event for a day](2026-12-26-webhook-events-survive-restarts.md), and a host whose link came back sent up to 1024 missed events, so a long outage ended in a flood of old news.

The exemption of warnings below was withdrawn by [old events are not replayed](2026-12-30-old-events-are-not-replayed.md).

## Decision

- **An event is worth sending by itself for 30 minutes** (`protocol.StaleEventAge`). Older ones are counted in one `events.backlog` with their types and times. The state of things is in `kaji control status` and the digest, which a manager reads after a gap anyway.
- **What is a warning or worse is exempt** (`HookEvent.Important`, see [severities](../feature/2026-12-27-events-have-a-severity.md)), and so is the end of a wait: they may need somebody, and no later event repeats them.
- **The sender sums up in its queue.** The summary goes to the end, so that the numbers of a host stay in order, which the receiver relies on. It takes in an earlier one that is still waiting, and has a new ID each time, because the receiver could have the earlier one although its answer got lost. A new summary waits a second for the rest of what a host sends.
- **`kaji control follow` reads the file.** Its cursor is the ID of the last event and the last number of each host, written after each event was printed. The ID finds the place in a file that was copied or rewritten, and the numbers tell repeated events in one that was begun anew. The rule for repeated events is that of the receiver.
- **The first start of a reader begins at the end of the file**, and writes its cursor at once.
- **Latency is measured from the event to the answer of the receiver** for the last 1000 deliveries, in `kaji control status`, and to the output in `kaji control follow`.

What asks for somebody goes before the summary and the rest, see [questions pass the backlog](2026-12-27-questions-pass-the-backlog.md).

## Alternatives considered

- **Drop old events in the receiver**: one place. The file would no longer be a full record, and what the reader misses while it is away would still come old.
- **A byte offset as the cursor**: no search at the start. It points into the middle of another line once the file is replaced.
- **Write the cursor before an event is printed**: nothing can be printed twice. A crash in between would lose the event, which nobody would notice.
- **A setting for the 30 minutes**: nobody asked for another value.

## Consequences

- A question that waited over 30 minutes for the receiver is still sent, followed by its `session.resolved` if it is settled.
- The age is taken from the clock of the host that the event is from. A host whose clock is over 30 minutes behind has all its events counted as old.
- A crash between printing an event and writing the cursor prints that one event again.
- A reader that does not use `kaji control follow`, such as `tail -F`, still repeats lines when it restarts.

## Verification

`follower_test.go` in `packages/daemon/automation/eventhooks` restarts both sides, replaces the file, fails an output and has an outage of the receiver over a restart of the sender. `TestControlEventReachesTheReaderOnce` in `packages/daemon/server` sends an event from a daemon through the receiver to a reader within 5 seconds, and restarts both.
