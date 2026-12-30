# Agent Note: Fresh questions beat replayed backlog summaries

Status: implemented

## Problem

A control webhook could restore the same `events.backlog` summary more than once after a restart. The normal lane was allowed to post a restored summary immediately, racing the asking lane, so a fresh `needs_input` question could arrive at Muse after replayed backlog noise.

What was replayed besides the summaries is the subject of [old events are not replayed](2026-12-30-old-events-are-not-replayed.md).

## Decision

- Deduplicate restored backlog summaries by their server, count, time range and per-type counts before the sender starts.
- Give a restored summary a short settle period, and hold it while the asking lane has an event waiting. The asking lane wakes the normal lane after it drains, so a question or resolution keeps its priority without blocking on a normal event already in flight.
- Keep the question payload produced by the control center unchanged: it carries the host name, session ID, `needsInputSince` and each need's `ageSeconds`. Answering the wait continues to emit one `session.resolved` event.

## Alternatives considered

- Sending all three lanes through one lock would make every question wait for a slow normal delivery. The asking lane remains independent, and only a normal backlog summary waits while an asking event is pending.
- Dropping all restored backlog would hide useful delivery history. Identical summaries are collapsed and one representative is still delivered.

## Consequences

- A restored backlog summary can wait briefly after startup so a question that is already being produced wins the race. A normal event already in flight is not interrupted.
- Summaries with different ranges or type counts remain separate because they may represent different lost events.

## Verification

`TestSenderDedupesReplayedBacklog` verifies ordering and one summary at the sender. `TestFreshQuestionBeatsReplayedBacklogAndResolves` starts a real daemon with duplicate restored summaries, checks question host/session/age metadata, answers it, checks the resolved event, and verifies one backlog summary. The focused eventhook and server tests pass.
