# Agent Note: A swarm is seen and ended in the app

Status: implemented

## Problem

The daemon knows for every task of a swarm whether it runs or waits and why, and what the swarm used of [its budget](2026-12-26-a-swarm-has-a-budget.md). Only `kaji swarm status` showed it. In the app a swarm was a list of subagents: tasks without a worker did not appear at all, and nobody could tell a slow swarm from a stuck one. To end a swarm, the user had to stop each worker, and the scheduler then started the next task from the queue in its place.

## Decision

- **The lead's conversation shows its swarms**, where its subagents and its work in the background are already: a chip above the composer on the desktop, the sheet of what goes on beside the turn on the phone. It has the money and the time used, the tasks at work, the waiting ones in the order they get their turn, and the done ones.
- **A waiting task has a cause besides its reason.** The reason is a sentence of the daemon in English. The cause is one of four words, so the app says it in the user's language, and shows the sentence only where it names a computer and what that lacks.
- **The app reads the status again when the daemon says that something changed**, with one read at a time. `swarms.changed` carries nothing: a swarm of 30 tasks makes many events at once, which end in one read. Money and time grow without an event, so an open panel also reads every 5 seconds.
- **Every change is told once it can be read, without the orchestration lock.** Nothing corrects a client that read too early or was not told. So a task that is dropped is gone before the event, and the end by the user and another number of workers are told although they are no entry of the log. An entry that could not be written is told all the same, since the task changed. Event hooks leave out what has no kind.
- **`swarm.end.request` ends a swarm the way its budget does**: the end is stored first, waiting tasks are dropped, workers are stopped on every host, and the lead gets its one message. The message says that the user ended it and that the lead must not go on with the rest unasked.
- **Workers are stopped as by Stop in their own conversation.** The end of the budget leaves a card with a limit and an error on each worker, since the user did not ask for it. Here the user did, and ten sessions that ask for attention would be wrong.
- **It needs the permission to stop a session**, while reading needs only that to list them.

## Alternatives considered

- **Send the whole status with the event**: saves the read. Every change would send all tasks of all swarms to every client, most of which show none.
- **Tell only what the log has**, so that an event is never missing in `kaji swarm events`. The log is a history. When the disk is full, the app would show workers that ended long ago, and the event hooks would lose their end.
- **Stop the workers and cancel the queue from the app**: works with older daemons. Between the two the scheduler starts new workers, a restart in the middle forgets the rest, and the lead would be told of errors.
- **A page of its own for swarms**: room for a graph and a history. A swarm belongs to the conversation that started it, and is gone when it is done.

## Consequences

- With a daemon from before this change the app shows a swarm as it was when the app connected and while the panel is open, and offers no end.
- What a swarm did is only in `kaji swarm events` and in the lead's message once it is over.

## Verification

`swarm_budget_test.go` in `session` ends a swarm with a done, a running and a waiting task, and one with a worker on another host. `swarm_events_test.go` reads the swarm in the listener after each change. `swarm_status_test.go` in `server` covers the request, the event and the permission, `swarm_cli_test.go` the command. The scenarios `TestKajiSwarmPanel` and `TestKajiPhoneSwarm` look at the queue of a demo swarm, leave the question unanswered once, and end the swarm.
