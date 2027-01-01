# Agent Note: A late question is checked before it is told

Status: implemented

## Problem

A manager got questions about 18 hours after they were asked, and the digest counted sessions in `needs_input` for which `kaji question ls` and `kaji permit ls` showed nothing. Both have the same root: what counts as a wait was decided in several places, from what each happened to have.

- [Old events are not replayed](2026-12-30-old-events-are-not-replayed.md) kept one exception from `protocol.StaleEventAge`: a question that nothing in the queue ended was sent for up to a day. The webhook of a single daemon ends a wait with the next `session.state`, which is no question and so waits in another lane. The lane of the questions never saw it and sent answered questions a day later. The reader of a file had the same gap.
- A receiver that was away got each old question with the time of that day.
- `SessionHookState` took the mark of a request for a wait also when the request was gone and the session idle. The list `needsInput` of the digest left such a session out, but its count per host, the inbox and `kaji control sessions` did not.
- What a session says it needs with `report_progress` counts as `needs_input`, but no list of the command line had it.

The queue files of the control computer in the report were not at hand. Tests reproduce each point.

## Decision

- **No event over 30 minutes old is told by itself**, whatever its type.
- **The sender asks before it drops an old question** (`eventhooks.Standing`). The daemon knows its sessions and the control center those of the fleet. A wait that is still open is told as a new event with its present needs, the time of now and the time of the question in `needsInputSince`. One that is over is only counted. While its host is away the question stays back, for a day at most, and holds up nothing.
- **A question that the receiver had five times without an answer is not renewed**, as the receiver has it.
- **A reader has nobody to ask**, so its summary names the sessions that still wait by all it has read (`backlog.waiting`), and those that no longer do although that was told (`backlog.resolved`). The summary of the sender has the second list too.
- **The state that follows `needs_input` ends the wait** like `session.resolved` (`endsWait`).
- **A mark without a request is no wait** in `SessionHookState`, in every status of the session. The daemon marks a session together with its request and has nobody to hand an answer to without one.
- **The control center corrects older hosts where their state comes in** (`watching`, `applyLocked`), and not in each list.
- **Each request in the digest says in `list` where its host lists it**, so the digest, `question ls` and `permit ls` add up. Reported needs are in none of the three: [a session that stopped with a need is blocked](2027-01-01-a-session-that-stopped-with-a-need-is-blocked.md) replaces the first answer, which listed them in `question ls`.

## Alternatives considered

- **Only have the lane of the questions see later states**: the smallest change. A question whose end was lost would still come a day late, and an open one with the time of yesterday.
- **Drop every old question**: simplest, and nothing is ever late. A session whose question was asked while the receiver restarted would wait until somebody reads the digest.
- **Name open questions only in the summary, in the sender too**: one mechanism. The answer can arrive between the summary and its delivery, and receivers that act on `session.question` would not act on it.
- **Leave reported needs out of the digest**: the numbers agree as well. Sessions that are blocked on a person would vanish from it, so they have a list of their own there.

## Consequences

- An open question is told again as a new event each half hour that the receiver is away, with a new `id`. Only the last one waits in the queue.
- A session of an older host with a leftover mark is shown as `done`.

## Verification

`ended_wait_test.go` and `standing_test.go` in `packages/daemon/automation/eventhooks` have an 18-hour-old queue whose question was answered, is open, or is of a host that is away. `TestAnOldQuestionIsToldAsItStands` and `TestControlDigestLeavesOutAWaitWithNothingToAnswer` in `packages/daemon/server` cover the control center, `TestAMarkWithoutARequestIsNoWait` in `packages/protocol` the state, and `TestCLIListsAgreeWithTheDigest` in `apps/cli` compares the three lists of a running daemon.
