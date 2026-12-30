# Agent Note: Questions pass the backlog

Status: implemented

## Problem

A manager got events hours late and again, and heard of a new question only when a person reminded it. [One summary of old events](2026-12-27-old-events-arrive-as-one-summary.md) did not prevent that, because one event could still hold up all others in two places:

- The sender retried an event at the head of its queue. A receiver that took the event and did not answer within 10 seconds counted as one that cannot be reached, so the same event was sent again for 30 minutes, and a failure for a day, with everything else behind it.
- `kaji control follow` judged the age of all events it had read at once and then printed them in order. Behind an output that takes its time with each, the last ones were printed long after they had become old, and a question that arrived meanwhile came after all of them.

Tests reproduce both. The computer of the manager in the report was out of reach for this work, so which of the two it met is not known.

## Decision

- **What asks for somebody has a lane of its own** (`HookEvent.Asks`): `session.question`, `session.permission_requested`, `session.stuck` and `session.state` with `needs_input`, and `session.resolved`, which must not arrive before the question it ends. The lane is a second sender with its own queue file (`*-queue-asking.json`), and tries again after at most 2 seconds while the receiver cannot be reached.
- **The lane has its own `stream`.** A receiver leaves out an event whose number and time are not newer than the last of its stream, so two lanes with common numbers would lose events at receivers that are installed already.
- **An event without an answer lets the others by.** It gets a new number when it is tried again, for the same reason, and keeps its `id`. Below warning it is given up only after the receiver took other events after five of its attempts: then it is this event, and not the receiver.
- **The reader chooses one event at a time**, by [severity](../feature/2026-12-27-events-have-a-severity.md) and with [new ones before old ones](2026-12-28-new-events-pass-a-standing-backlog.md), and judges the age at that moment. The cursor file lists what was handed on before older events (`ahead`), so a restart neither repeats nor loses any.

## Alternatives considered

- **Only drop an event sooner**: a small change. A receiver that hangs for two minutes would lose events, and a question would still wait for those attempts.
- **Put questions at the front of the one queue**: no second stream. The attempt on its way can take 10 seconds, and the older events behind the question would then have older numbers, which receivers leave out.
- **A shorter timeout**: the documented 10 seconds are what receivers were built for.

## Consequences

- `session.state` with `needs_input` can arrive before an older event of the same session. `time` tells which is newer.
- A receiver that answers no event at all still gets each again until it is 30 minutes old, and has to leave out the `id` it knows.
- A question that gets no answer itself holds up the next question for one attempt, at most 10 seconds.
- What a program has read from the pipe of `kaji control follow` into its own memory is out of Kaji's hands. It gets those events first. Outside Linux that goes for the whole pipe.
- An older Kaji that reads the cursor file ignores `ahead` and repeats those events once.

## Verification

`question_first_test.go` in `packages/daemon/automation/eventhooks` has a receiver that never answers one event, one that breaks off, a restart of the sender, and an output that is slow. `TestQuestionReachesTheReaderPastAStuckEvent` in `packages/daemon/server` has a session of a daemon ask while another event is stuck, and expects the question at the reader within 5 seconds.
