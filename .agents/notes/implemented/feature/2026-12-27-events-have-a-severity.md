# Agent Note: Events have a severity

Status: implemented

## Problem

A manager that reads the webhook had to know every event type to tell a failed rollout from the progress of a session. Kaji itself treated them nearly alike: a failure waited behind progress reports, a full queue dropped whatever came next, a refused event was gone after one attempt, and a warning over 30 minutes old was only counted.

## Decision

- **Five severities as in a log**: `debug`, `info`, `warning`, `error`, `critical` (`event_severity.go`). They follow from what the event says, so `host.pressure` can have each from `info` to `critical`, and the sender sets them, whatever a host claims. `critical` is only a severe lack of disk space: everything on the host fails then, and it does not pass.
- **An unanswered question is a warning, and an error once it is escalated.** Its end is `info`.
- **From `warning` on nothing is lost to noise control** (`HookEvent.Important`): not summed up for its age, not dropped from a full queue, and tried again for a day when the receiver refuses it. The queue has no limit for these. What is less is summed up instead of dropped, so that at least its number is known.
- **The most severe of the waiting events goes first**, in each lane of the sender and in `kaji control follow` (`mostUrgent`). Important ones over 30 minutes old come after the newer important ones, see [new events pass a standing backlog](../bug-fix/2026-12-28-new-events-pass-a-standing-backlog.md). Other important events got a lane beside that of the [questions](../bug-fix/2026-12-27-questions-pass-the-backlog.md), so that neither waits for one that gets no answer.
- **Beginning and end of the same thing keep their order** (`HookEvent.Condition`): the wait of a session, the link of a host, its shortage, an agent on it, its config, the conflicts and the checks of a pull request. The end is as safe from being summed up as the beginning, and an earlier event goes with the urgency of a later one of the same condition. By severity alone `session.resolved` would come after the next question of the session and seem to end that, and `host.offline` could arrive after `host.online`, or alone.
- **Events get their numbers when they are sent**, no longer when they happen. A receiver leaves out an older number, which every change of the order would cause.
- **The receiver does not sort its file.** It is a record of arrival that others may read while it grows. Sorting is for whoever hands events on.

## Alternatives considered

- **A severity for each type, in a table**: simple to document. A host that is short of memory for a moment and one whose disk is full have the same type.
- **Let the user set severities**: nobody asked for others, and a manager can judge by the type as well.
- **One lane sorted by severity**: fewer streams. An error that gets no answer would hold up a question for 10 seconds.
- **A limit for important events too**: bounded memory. It would drop errors in the longest outages, when they matter most.

## Consequences

- A receiver that is away for a day while thousands of sessions fail makes the daemon keep and write thousands of events.
- After a day without a receiver that takes it, an important event is given up, with an error in the log of the daemon.
- A receiver that refuses an event for good gets it again for a day, at last every 5 minutes.
- An outage of hours ends with the warnings and errors of these hours, not only with failures.
- A host whose link is down keeps its last 1024 events of any severity for the control center. When there were more, the center reports the difference of the states, which has failed and waiting sessions but no other failures of that time.
- `info` events can arrive before older `debug` ones, so `session.idle` before the `session.finished` of its turn.
- The end of a condition passes its beginning when the receiver did not take that at the first attempt. Holding the end back would let one refused event stop all later ones about the same session. `time` tells which is newer.

## Verification

`event_severity_test.go` in `packages/protocol` has the severity of the types. `severity_test.go` in `packages/daemon/automation/eventhooks` fills a small queue with old and new events, restarts the sender and has the receiver refuse each failure twice: every important event arrives once and all others are counted. It also checks the order at the receiver and at the reader, and that of a wait and of an outage.
