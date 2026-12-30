# Agent Note: Readers follow the control computer

Status: implemented

## Problem

Events of 2026-12-27 reached a manager on 2026-12-29, 42 hours late, and it heard nothing of six sessions in `needs_input`. It read `events.jsonl` on pve3, a computer that no longer had the control. The queues of [questions pass the backlog](2026-12-27-questions-pass-the-backlog.md) and [new events pass a standing backlog](2026-12-28-new-events-pass-a-standing-backlog.md) could not help, because nothing new came to that file. A move of the [control](../architecture/2026-12-27-one-control-computer.md) broke the way to a reader in three places:

- `kaji control follow` read a file of its own computer only. The file and the webhook that fills it stay behind when the control moves.
- The new control computer dropped every event while it had no `control_center.webhook_url`, which is a setting of one computer.
- The first contact with a host took its state over in silence. A session that waited already was in no event of the new control computer, except `session.stuck` later, which needed the webhook too.

`TestReadersFollowTheControlComputer` reproduces the last two without the computers of the report, whose files were not at hand.

## Decision

- **The control computer keeps a journal of its events** (`eventhooks.Journal`, `control-events.jsonl` in the Kaji home), whether or not it has a webhook. `control_center.events` applies to both. It keeps 72 hours, at most 10,000 events or 64 MB.
- **`control.events.request` reads it after a position and is held until there is an event**, for at most 10 seconds. An event is therefore pushed, and a reader that still asks the former control computer finds out after 10 seconds at the latest. Any daemon passes the request to the computer that has the control now.
- **`kaji control follow` without `--file` reads that** (`eventhooks.Feed`), through the daemon of its computer. The order, the summary of old events and the cursor are those of the reader of a file, so a backlog drains behind what happens now.
- **A position is a stream, a number and a time.** Another control computer has another stream. It then goes by the time of the last answer and gives a minute more, as clocks differ.
- **Who takes the control over tells of the sessions that wait already**, with `session.question`, once for each host it meets for the first time and for its own. This goes to the webhook as well.
- **A digest is made while somebody reads**, not only for a webhook.
- **A computer without the role sends nothing to `control_center.webhook_url`** after `control.moved`. It went on with the events of its own sessions, so the file that was left behind kept growing and looked as if the fleet still reported to it.
- **A host that is not told of the fleet says so.** A cloud node takes itself for its own control computer, and advised to set `control_center.enabled`. It would then follow only itself, and its reader would hear of nothing else. While another daemon is linked to it, it names the control computer as the place to read.

## Alternatives considered

- **Move the webhook setting with the role**: receivers would go on unchanged. The address is mostly `127.0.0.1`, where the new control computer has nothing or another program.
- **The former control computer forwards events to its old receiver**: no change for readers. The usual reason for a move is that this computer is away.
- **Push frames as for `control.watch`**: no request every 10 seconds. A daemon in between would have to keep subscriptions and renew them at each move and lost link, while a request finds the control computer anew each time.
- **Copy the journal to a standby**: no event of the last seconds before a failure would be lost. What still matters then is who waits, and the new control computer knows that from the hosts.
- **Have `--file` switch over by itself**: old command lines would be cured. A receiver may rightly be on a computer without the control, so its file says nothing about who should be read.
- **Let a cloud node ask over the link that the control computer opened**: `follow` would work there too. Events have the titles, questions and repositories of every host, and a node is given only what its own work needs.

## Consequences

- A command line with `--file` still falls silent after a move, with `control.moved` as the last event. Its summary names the command without `--file`. Whoever runs one on pve3 has to change it once.
- A reader hears again of a question that is still open when the control moves, with another `id`.
- What happens on a former control computer that the new one cannot reach is told nowhere, until that one reaches it.
- Events other than open questions that the former control computer had not yet handed out are not repeated by the new one.
- Every event is written to disk once more on the control computer, without a sync. After a crash of the computer the last events can be missing; the numbers go on 256 further, so a reader misses none that follow.
- The daemon of the reader and the control computer both need this version. Until then the command says so and tries again every second.

## Verification

`TestReadersFollowTheControlComputer` in `packages/daemon/server` has a reader on a third computer and no webhook: a question arrives within 5 seconds, six sessions ask while no computer has the control and are told once the next one has it, and the reader goes on after its own restart and through the former control computer, with no event twice. `journal_test.go` in `packages/daemon/automation/eventhooks` covers the wait, restarts, a line that was cut off, a journal that dropped events, and a backlog of 42 hours that drains behind a new event. `TestTheFormerControlComputerTellsItsReceiver` has a session of the former control computer ask after the move, which its receiver does not hear, and `TestAHostOutsideTheFleetNamesWhereToRead` covers the advice.
