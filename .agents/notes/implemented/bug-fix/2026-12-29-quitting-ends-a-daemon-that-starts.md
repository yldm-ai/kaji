# Agent Note: Quitting ends a daemon that starts

Status: implemented

## Problem

The app starts its daemon as a detached process and stops it on quit through the handle it gets once the daemon answers. Someone who quit before that left the daemon starting. It came up without an app, held the home and ran until the next launch of the app adopted it or the computer restarted. The same happened when the app quit while an update replaced the daemon: the old one was gone, and the new one, or the old one started again after a failure, came up later.

A daemon is meant to stay in two cases only: the user turned on that sessions keep running after the app quits (`kaji.daemon.keepRunningAfterQuit`), or the other product, Kaji or Kaji Studio, uses the same home.

## Decision

- `AppState.shutdown` closes `quit` unless the setting keeps the daemon, and waits for at most ten seconds until no daemon is being started or replaced (`daemonStart`, `endDaemonStarts` in `apps/kaji/internal/state/daemon_lifecycle.go`). With the setting on, quitting neither waits nor ends anything.
- `control.StartOptions.GiveUp` is asked while a daemon starts. Once it is true, `control.Start` ends the process it began, by request first and by force after five seconds, and returns `ErrGivenUp`. A daemon that ran already, one of a service or one that somebody else started is never ended this way, since `control.Start` knows only the process it began.
- `ReplaceWith` does not start the previous version again after that. With the other product active it goes on and leaves it the new daemon.
- A start that takes longer than the app waits returns `control.LateError`, which names the process that goes on starting. The app keeps it until it has taken a daemon over, and ends it on quit. A replacement that is late is ended at once, before the previous version starts again.
- Reading the environment of the login shell no longer holds up a start that is given up.
- The setting is read after the daemon has come up, so a choice made while it starts counts.

## Alternatives considered

- **Let the daemon end when its app is gone**: it would have to know whether it is to stay, a choice that changes while it runs, and a crash of the app would take running sessions with it.
- **Record the PID before the daemon is ready, so that the ordinary stop finds it**: every reader of the record would have to tell a starting daemon from a serving one, and the app could still quit before the record is written.

## Consequences

- Quitting during a start takes until the daemon has exited, usually well under a second.

## Verification

- `TestQuittingEndsADaemonThatStarts` in `apps/kaji/internal/state/local_start_test.go`, with the setting off and on; without the change the daemon still runs when the app has gone.
- `TestQuittingGivesUpAReplacement` in `apps/kaji/internal/localdaemon/update_desktop_test.go`, alone and with the other product running.
- `TestQuittingEndsADaemonThatIsLate` and `TestEndingALateDaemon` for a start that took too long.
- `TestStartGivesUp` and `TestStartEndsALateDaemon` in `packages/daemon/control/control_test.go`, with a program that ignores the request to end.
