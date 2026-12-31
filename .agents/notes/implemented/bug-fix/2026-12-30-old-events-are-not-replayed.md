# Agent Note: Old events are not replayed

Status: implemented

## Problem

A manager got control events about a day late and in long runs, although [questions pass the backlog](2026-12-27-questions-pass-the-backlog.md), [new events pass a standing backlog](2026-12-28-new-events-pass-a-standing-backlog.md) and [fresh questions beat replayed summaries](2026-12-29-fresh-questions-beat-replayed-backlog.md) were released. Those changed the order of the events. That old ones are replayed was their rule: whatever is a warning or worse, or tells the end of one, was exempt from `protocol.StaleEventAge`.

- The webhook therefore sent every such event of the last 24 hours, and a reader got those of up to 72 hours from the journal, each by itself. With 25 hours of 40 failures and 40 questions that were asked and answered, 124 events arrived, and the answered questions looked open until their end came.
- `ageSeconds` was that of the moment the event was made. A question of yesterday said that it was asked 0 seconds ago, so nobody could tell it from a new one.
- A host whose link came back after a day, such as a laptop that slept, sent up to 1024 missed events, which the control center passed on one by one.
- A receiver that works on an event before it answers got the same old question again for a day.
- A question of a session that came to a stop was stamped 15 seconds ahead of the clock, so it could seem newer than its answer.

The files of the computers in the report were not at hand. Tests reproduce each point; which of them the manager met most is not known.

## Decision

- **Age counts for every severity** (`HookEvent.Stale`). What is over 30 minutes old when its turn comes is counted in one `events.backlog`, in the sender and in the reader. The summary has the severity of the worst event it counts, so that a reader that only looks at errors sees it, and is never urgent.
- **What a session still waits for is told however late, once** (`expired`). This exception was withdrawn by [a late question is checked before it is told](2026-12-31-a-late-question-is-checked-before-it-is-told.md); the rest of this point describes how it was. The last question or escalation names all needs and replaces the ones before it; the end of the wait replaces all. The end is told late only when its question was told before, since a reader would otherwise keep that open.
- **Ages are those of the delivery** (`aged`), at every attempt and when a reader prints. The rest of the event stays as it arrived.
- **A host that was away for longer than that tells what is now** (`longAwayLocked`). Its sessions are compared with the last known state, as after a restart of its daemon. A question that is still open is a new event with the time it was asked in `needsInputSince`.
- **An event that arrives over a live link just happened.** With a clock that is over 30 minutes behind, all events of a host would now be left out, so they get the time of the control center.
- **`more` in the answer of `control.events.request`** says that later events exist already. A reader holds old questions back until it has those, as they may be the answer.
- **An old question that gets no answer from the receiver is given up** after five attempts between which it took others. A new one that the receiver refuses is tried again after at most 15 seconds, not 5 minutes.
- The asking and the urgent lane pass what they leave out to the summary of the normal lane, so that there is one.

## Alternatives considered

- **Another change of the order**: tried three times. A reader that handles one event at a time still works through all of yesterday.
- **Drop old events without a count**: nobody would know that something is missing and that `kaji control status` is worth a look.
- **Leave out open questions too, as the digest has them**: simplest. A session could wait for hours because its question was asked while the receiver was restarted.
- **Keep the last state of every condition**, such as `host.offline` or `pr.checks_failed`: complete. Fifty pull requests with failed checks would be a replay again, and `kaji control status` has the state.
- **Have the reader ask whether a question is still open**: exact. Files of a receiver can be read without a daemon, and the end of each wait is in the same stream anyway.

## Consequences

- An old failure is only a number in a summary. Its details are in `kaji control status` and the digest. This withdraws the promise of the earlier notes that important events are never summed up.
- Failures of single turns on a host that was away are not told one by one; a session that is still failed is.
- The body that `kaji control follow --json` prints can differ from the one received in `ageSeconds` and `summary`, so a signature over it no longer fits.
- A daemon that does not know `more` leaves it out. Its reader can then get an old question whose end is in the next answer.
- `kaji control follow --file` on a computer that lost the control still gets nothing, see [readers follow the control computer](2026-12-29-readers-follow-the-control-computer.md).

## Verification

`stale_replay_test.go` in `packages/daemon/automation/eventhooks` has a day of failures, answered, open and already told questions for a reader and for a webhook, a feed that is read in parts, several permissions of one session, a receiver that never answers, and one that refuses a question which is answered meanwhile. `TestHostThatWasAwayForADayTellsWhatIsNow` in `packages/daemon/server` has a host come back after 25 hours.
