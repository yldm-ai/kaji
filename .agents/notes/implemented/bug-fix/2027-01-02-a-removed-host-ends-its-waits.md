# Agent Note: A removed host ends its waits

Status: implemented

## Problem

A manager was reported to get events of a day ago again, after [a late question is checked before it is told](2026-12-31-a-late-question-is-checked-before-it-is-told.md) and [the pipe on macOS holds one event](2027-01-01-the-pipe-on-macos-holds-one-event.md) were released.

The reader is known now. It runs `timeout 12 kaji control follow --json --cursor <file> | grep "^{" | head -20` on a connected Linux host, over and over. With a copy of its cursor set back by 24 hours, release 0.3.0.105 told 7488 old events as one `events.backlog`, as it should. But that summary named 37 sessions that still wait, while the digest had 3. 34 of them were on cloud nodes that had been destroyed since.

`session.resolved` was only sent after an event of the session or an answer of its host. A host that is removed sends neither: `hostsChanged` forgot it with the waits that had been told, and those it found removed after a start of the center likewise. A reader has only the events to go by, so the question stayed open for as long as the journal keeps it, which is 72 hours.

## Decision

- **The center ends the told waits of a host that it stops following** (`removedLocked`) with `session.resolved` and the state `archived`, as for a session that is gone. That holds for hosts that were removed while the center was down too, whose name is kept in `control-center.json` for that.
- **A host that is followed under another address keeps its waits.** The answer to its watch then ends those that are over.
- **A center that loses the role ends nothing.** The hosts are still there, and the next control computer tells of them.
- **A host that is offline ends nothing** either: it can come back with the question open.

## Alternatives considered

- **Have the reader end the waits of a host at `cloud.destroyed`**: no change of the center. The event names the node and not the server, other hosts are removed without any event, and each reader would need the rule.
- **Leave out of the summary what waited for longer than some hours**: also hides questions that are open, which is the one thing that the list is for.
- **Have the reader ask the control computer which waits are open**: exact, but the file of a receiver is read without a daemon.

## Consequences

- Waits of hosts that were removed before this change stay in the journal until they are 72 hours old. Only a reader whose cursor is before them sees them, in one summary.
- A question that nobody answered before the node was destroyed ends like an answered one. `cloud.destroyed` tells of the node.

## Verification

`TestRemovedHostEndsItsWaits` in `packages/daemon/server` removes a host while the center runs and while it is down, moves one to another address, and turns the setting off.
