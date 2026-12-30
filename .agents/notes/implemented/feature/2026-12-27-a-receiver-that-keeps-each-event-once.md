# Agent Note: A receiver that keeps each event once

Status: implemented

## Problem

The [webhook of the control center](../bug-fix/2026-12-26-webhook-events-survive-restarts.md) delivers at least once and leaves the rest to the receiver. The one in use was a script of ten lines in a login session. It ended with the computer, wrote repeated events twice and answered before the event was on disk. It could not notice a gap either: `sequence` began at 1 with each start of the daemon, 32 times in one day.

## Decision

- **Numbers belong to a `stream` and outlive the daemon.** `sequence` counts all events of a webhook, `hostSequence` those about one `serverId`. The sender keeps them beside its queue (`control-webhook-queue-numbers.json`). Without that file a new stream begins.
- **The numbers are written every 256 events and at the stop.** After a crash they go on 256 further. No number is used twice, and the gap says what is true: events could have been lost.
- **`kaji control receive` is the receiver.** It appends a line, syncs it, and only then answers. The file is its only state: at the start it reads the IDs and the last number of each host from it, and removes a last line that a crash cut off, whose event is sent again.
- **An event is left out by its ID, or by a number that is not new together with a time that is not new.** The number alone would silence a daemon whose home came back from a backup.
- **The line has the format of the script it replaces**, with the body as a string, so that readers and files go on.
- **`install` makes it a systemd user service** that is started again without a limit, since the binary can be on a disk that is mounted late. It fails when the receiver does not answer, as when an old one has the port.

## Alternatives considered

- **The receiver asks the daemon for events after a number**: no open port. The daemon would need a log of all events for as long as a receiver may be away, while its queue already keeps what was not taken. The control computer has such a log since [readers follow it](../bug-fix/2026-12-29-readers-follow-the-control-computer.md); a webhook stays for programs that are not Kaji.
- **Start `sequence` at 1 with each daemon and add an epoch**: nothing to keep. Each restart is then a possible loss that a receiver cannot rule out, and a control center restarts with every merge.
- **Write the numbers with each event**: no gap after a crash. It is a synced write for each event, which the queue avoids for the same reason.
- **A file with the position of the receiver**: a faster start. It can disagree with the events after a crash.
- **launchd as well**: the receiver runs on macOS in a terminal. Nobody runs a center's receiver there yet.

## Consequences

- Whoever acts on the events reads the file with `kaji control follow`, which has a cursor and leaves old events out, as [old events arrive as one summary](../bug-fix/2026-12-27-old-events-arrive-as-one-summary.md) says.
- An event that the sender gave up, or that a full queue dropped, shows as a gap.
- The receiver remembers 100,000 IDs, and reads the whole file at its start. Whoever moves the file away begins a new one, and what came before the move is known until the receiver restarts.
- Events of a daemon without numbers are told apart by their ID only.

## Verification

`TestControlEventsReachTheReceiverOnce` in `packages/daemon/server` causes each event at its source, reads it from the file of a receiver, replays all of them after a restart of the receiver, restarts the daemon while the receiver is away, and checks that IDs are unique and that no number is missing. `receiver_test.go` in `packages/daemon/automation/eventhooks` covers cut lines, a moved file, signatures and the numbers after a crash.
