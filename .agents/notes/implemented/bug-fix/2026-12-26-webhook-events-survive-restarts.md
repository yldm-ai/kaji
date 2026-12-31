# Agent Note: Webhook events survive restarts and an absent receiver

Status: implemented

## Problem

A manager that relies on the webhook of the [control center](../feature/2026-12-26-control-center.md) does not poll, so an event that is lost is never heard of. The deliveries themselves worked, and a changed config applied at once, but events got lost in between:

- A rollout restarts the center with every merge. It then took over the state of its hosts silently, so a session that ended meanwhile was not reported.
- Events that were not delivered within two seconds of the stop were dropped.
- A receiver that was away was tried five times in about ten seconds.
- A session that stopped at a limit, or whose turn was cut off, is `waiting_input` since [finished sessions leave the list](../feature/2026-12-26-finished-sessions-leave-the-list.md), which no event of the default ones reported.
- Nothing told of the end of a rollout, and there was no way to check the receiver but to wait for something to happen.

## Decision

- **The center writes down what it knows of its hosts** (`control-center.json`, `control_state.go`): the position in each host's event log, the states of the sessions, and what was reported already. It is written every 5 seconds when it changed and at the stop. The existing answer to a watch then gives the missed events, or the difference when the host restarted too.
- **Its own sessions are compared 15 seconds after the start.** Until a session is taken up again, it can look as if it had ended. One that changed since the start has reported that itself and is left out.
- **`session.question` also reports `waiting_input`**, once a session that was in another state has been in it for 15 seconds. A new session without a message is not one. The delay is for sessions that their daemon is still taking up again.
- **State older than three days is not used**, as for pull requests: nobody wants a flood of old events.
- **Undelivered events are in a file** (`control-webhook-queue.json`, `event-webhook-queue.json`), written synchronously for every queued event before delivery wakes, as well as at the stop. This closes the crash window before any attempt, at the cost of one atomic write and, after a successful emptying, one file removal per delivered event. `Emit` never waits for the receiver, but file-backed senders do wait for disk I/O.
- **A receiver that does not answer is not one that refuses.** While it cannot be reached an event is tried until it is 30 minutes old and becomes part of [one summary](../bug-fix/2026-12-27-old-events-arrive-as-one-summary.md), and one that is a [warning or worse](../feature/2026-12-27-events-have-a-severity.md) for a day, with at most about 15 seconds between two attempts. An answer of 408, 429 or 5xx is tried five times for an event below warning, so that one event the receiver cannot take does not hold up the others for long.
- **Delivery is at least once.** `X-Webhook-Id` and `X-Webhook-Event` repeat the `id` and the `type` of the body. They are what the generic HMAC preset of Kaji's own webhooks reads, so a receiver can drop a repeated event before it parses it.
- **`rollout.done` and `rollout.failed` came from the state file of `kaji rollout` at first.** They are part of the [rollout events](../feature/2026-12-27-rollout-events.md) now, which the rollout records in a log of its own.
- **`kaji control test` posts past the queue** and returns the status of the answer. It ignores `control_center.events`, and says so when they leave the type out. The sample has `test: true`.
- **`kaji control status` shows the delivery**: the last one, how many events wait, and the last error.

## Alternatives considered

- **`kaji rollout` calls the daemon when it ends**: no file to look at. The rollout replaces that daemon on the way, so the call can meet none, and would need a queue of its own.
- **Wait for a failed attempt before creating or updating the queue file**: this was the cheaper original behavior, but a process killed while any request was in flight lost newly queued events before the retry path could persist them.
- **Write every event to disk before it is sent**: this is the chosen decision despite the write cost, because the state comparison after a restart cannot recover transient events that never reached the receiver. The queue file remains the existing recovery and deduplication format.
- **Send the secret itself in a header**: easier to check. It would be in the log of every proxy on the way, while the signature is worth nothing for another body.
- **Give each event its own retries, in parallel**: an event the receiver cannot take would hold up nothing. The order would be lost, and `session.idle` could arrive before the question that preceded it. Only questions and events without an answer leave the order, see [questions pass the backlog](2026-12-27-questions-pass-the-backlog.md).
- **GitHub webhooks for the pull requests**: rejected in [pull request events](../feature/2026-12-26-pull-request-events.md).

## Consequences

- A receiver can get an event twice, with the same `id`, after a crash or when its answer was lost. A crash before any response now replays the persisted event instead of losing it.
- File-backed event production performs synchronous atomic queue writes, which adds disk latency to the caller but makes every queued event recoverable across a hard restart.
- Events that wait over a restart keep their numbers, which [go on](../feature/2026-12-27-a-receiver-that-keeps-each-event-once.md).
- The queue holds 1024 events below warning. When there are more, one summary takes in those that are too old, and the rest too only if that does not make room: a new event was lost in the summary of the old ones when a host came back and the receiver was slow.
- `control_center.events` that lists events does not get the new ones until they are added.

## Verification

`sender_test.go` in `packages/daemon/automation/eventhooks` has a receiver that comes back only after a restart. `control_push_test.go` in `packages/daemon/server` ends a session on a host while the center is down, and covers the center's own sessions, the disk, a read at the end of a turn and a sample of each type. `conflict_test.go` in `packages/daemon/repo/repowatch` covers conflicts.
