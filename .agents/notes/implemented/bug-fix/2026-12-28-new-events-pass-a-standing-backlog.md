# Agent Note: New events pass a standing backlog

Status: implemented

## Problem

A manager was reported to get control events about 25 hours late, although [questions pass the backlog](2026-12-27-questions-pass-the-backlog.md) was released. Measured with 0.2.1.189 between two daemons on one computer, an event is with the receiver after 1 to 12 ms and at the output of `kaji control follow` within 250 ms. The same build is a day late once a day of warnings waits:

- Warnings and errors never expire, and of the same [severity](../feature/2026-12-27-events-have-a-severity.md) the oldest went first. A reader that takes as long for an event as it takes until the next one happens stays behind by the same time forever. A new question also came after every old error.
- `mostUrgent` kept one `Condition` map across fresh and old events, so any fresh event for a host, session, provider, or pull request (`host.pressure`, `host.offline`/`host.online`, `session.question`/`session.resolved`, `pr.checks_*`, `pr.conflict*`) promoted every hours-old event of that condition into the fresh tier ahead of the fresh event and ahead of fresh events of equal or lower severity across the fleet.
- While `Sender.deliver` backed off retrying an old event, `Sender.outdated` did not yield to a newly arrived fresh or more urgent event, and `Sender.next` did not wake from `backlogSettle` when new events arrived.
- `Follower.choose` left `events.backlog` summaries older than `protocol.StaleEventAge` out of its backlog folding, so old summaries from the sender took turns ahead of fresh events below `warning`.
- `kaji control follow` wrote ahead into its pipe, which holds 64 KB, or about a hundred events. What it chose first came after all of these.
- An update replaces the daemon only. A `kaji control follow` that runs for days keeps the rules of the build it was started with.

This does not explain the report. On its hosts, 3041 events had taken 0.02 s to the receiver in the middle and 1693 s at most, and no `kaji control follow` was found running. Most likely, which is not proven, somebody read the file of a receiver that the control had moved away from: see [one control computer](../architecture/2026-12-27-one-control-computer.md), and [readers follow the control computer](2026-12-29-readers-follow-the-control-computer.md) for what prevents it. This note is about a lag that the reproduction shows and that a slow reader would meet.

Order alone did not end the reports: the old events still came, one by one. Since [old events are not replayed](2026-12-30-old-events-are-not-replayed.md) only open questions are still told when they are old, and the rules below about old important events apply to those.

## Decision

- **Important events that are over 30 minutes old (`protocol.StaleEventAge`) go after the important ones that are not**, in the sender and in the reader (`mostUrgent`). Within each group the severity decides, and `HookEvent.Condition` ordering stays within each age group (`freshConds` and `oldConds`) so an old event never inherits the fresh-tier rank of a newer one. Nothing is left out or summed up: the old ones follow as soon as nothing new waits.
- **In the reader, new events below `warning` take turns with the old important ones** (`Follower.choose`). They expire after 30 minutes and would do so behind a long backlog. `events.backlog` summaries older than `protocol.StaleEventAge` fold into the reader's single backlog summary so they do not steal turns from fresh events. The sender has a lane of its own for non-important events.
- **In the sender, retry backoff yields to more urgent events** (`Sender.outdated`), and waiting for `backlogSettle` wakes when a new event arrives (`Sender.next`), so a fresh event goes out as soon as the receiver is reachable again.
- **The reader chooses the next event when its output took the last** (`Follower.Await`, `Unread`). Linux (`FIONREAD`) and macOS (the size in `fstat`) tell the writer how much a pipe still holds. A pipe that nobody reads any more counts as empty, so that the write fails as before.
- **`kaji control follow` goes on in the build of the daemon** of its home. It looks for one every minute, also between two events of a backlog, and replaces itself after it saved its cursor.

## Alternatives considered

- **The newest first**: the simplest rule. A burst of new warnings would be told backwards, and the end of a wait before its beginning.
- **Keep one `Condition` map across old and new events**: would guarantee a fresh resolution (`host.online`, `session.resolved`) never precedes an hours-old opening (`host.offline`, `session.question`), but pulls an entire standing history of a recurring condition (`host.pressure`, link flaps, long-lived session waits) into the fresh tier ahead of fresh events across the fleet.
- **All new events before all old ones**: one rule for both. The steady `debug` events of a busy fleet could then hold back an old error forever.
- **Sum up old warnings**: the backlog would be gone at once. Important events are never to be lost to noise control.
- **A smaller pipe (`F_SETPIPE_SZ`)**: no waiting. The least is a page, which is still several events, and it needs Linux as well.
- **Replace the receiver too**: it would run the new build as well. Its unit names the file of a build, which is removed once nothing runs from it, and the receiver takes a millisecond.

## Consequences

- An old error comes after a new warning, and a fresh event for a condition that opened over 30 minutes ago arrives before the old opening event. Each old event's `time` tells that it is old, and both groups keep chronological order within each condition.
- While more new important events arrive than the reader takes, the old ones wait. They stay in the file, and the cursor remembers them.
- A follower with another home than the daemon's, or without a daemon beside it, has to be restarted after an update, and so has one that is older than this change.
- The receiver keeps its build until it is restarted.
- On Windows the pipe is written ahead as before. So it was on macOS until [the pipe on macOS holds one event](2027-01-01-the-pipe-on-macos-holds-one-event.md).

## Verification

`standing_backlog_test.go` in `packages/daemon/automation/eventhooks` covers a reader and a sender behind a standing backlog, including 32-hour backlogs sharing the same `Condition` (host pressure, link, session wait, pull request checks), stale `events.backlog` summaries, sender retry backoff yielding to fresh events, and fresh-event latency behind a large backlog; `unread_test.go` covers a pipe with and without a reader, and `control_follow_test.go` in `apps/cli/internal/sessioncmd` covers a change of the build within a backlog. With 600 warnings and errors of 25 hours and a reader that takes 50 ms for each, a question of a linked daemon was at the reader after 12 s before and 0.1 s now, and all events arrived.
