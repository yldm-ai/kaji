# Agent Note: A restarted daemon dismisses notifications

Status: implemented

## Problem

A phone or webhook that got a notification about a session or terminal is told to take it away once it is settled. The daemon kept what it had pushed in memory only. Every update restarts it and keeps the sessions and terminals, so what was closed, answered or read after that left its notification behind for good. The same happened to what ended while the daemon closed, because a closing daemon sends nothing any more.

## Decision

- The table `pushed_notifications` holds one row for each session or terminal with a notification: what it is about, the ID that the devices know the notification by, the reason and the time. It holds no title or text. A row is written before the notification goes out, so it is there after `kill -9` too.
- A row goes after its dismissal was sent. A session or terminal can get another notification meanwhile, so a row is only deleted if its time is still the same.
- A daemon that is closing leaves the row to the next one. That one looks through the rows when it has started, and dismisses what is about a terminal that is gone or a session that is gone or no longer asks for attention.
- A terminal that outlived the daemon gets back the attention that its notification is about (`terminal.Manager.RestoreAttention`). It shows in the apps again, and a report of its agent, a look at it or its end settles it as before the restart.

There are never more rows than sessions and terminals, and those that are gone lose theirs at the next start.

## Alternatives considered

- **A file in the home folder**: it needs its own writing and repair, while small records of this kind are all in the database.
- **A field in the record of the session and in the metadata of the terminal's worker**: two places for one thing, and the metadata is deleted with the terminal, which is when it is needed.
- **Deriving the notification from the attention of a session**: a session can ask for attention without a push, and one whose notification has to go no longer asks for it. The devices would get dismissals for what they never showed, and miss others.
- **Dismissing everything at the start**: the user would lose what still waits for them with every update.
- **Keeping the attention of every terminal across a restart**: the apps would show it for terminals without a notification too. That needs the reports of agents to be stored, and "working" would stay when the agent ended while no daemon ran.

## Consequences

- A dismissal that was sent just before the daemon was killed is sent once more. The devices ignore one for a notification that they do not show.
- A dismissal that no device could be reached for is not tried again, as before.
- Notifications that an older daemon pushed before the update to this version stay, because nothing recorded them.
- When the agent of a terminal goes on while no daemon runs, its report is lost. The terminal then shows that it waits until the next report.

## Verification

- `TestTerminalsThatOutliveTheDaemonTakeTheirNotificationsAlong` and `TestTheNextDaemonDismissesWhatEndedWithTheLast` in `packages/daemon/server`, `TestPushedNotificationsOutliveTheStore` in `packages/daemon/store`.
- With a built daemon and a webhook: a terminal whose agent asked, then the daemon stopped with SIGTERM and with SIGKILL and started again, then the terminal closed. The webhook got the dismissal both times.
