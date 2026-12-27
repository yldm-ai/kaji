# Agent Note: Logs can be read while the daemon does not run

Status: implemented

## Problem

"View logs" asks the daemon for its log, so it is greyed out exactly when somebody needs it: when the daemon does not start. The app shows one line with the reason and no way to the rest. What the app itself reports goes to a terminal that an app started from the Dock does not have.

## Decision

- **The file, when the daemon does not answer**: on the computer the app runs on, `LoadDaemonLogs` reads the end of `daemon.log` in the daemon's home itself. A daemon that was started and died has written its output there.
- **The way to it stands beside the reason**: the menu of the computers, which says why this computer's daemon does not answer, has "View logs". The row in Settings stays usable, too.
- **"Reveal in files"** in the dialog shows the log in the file manager, for a report that needs more than the last 200 lines. It is there only for this computer.
- **`app.log` beside `daemon.log`**: the desktop app and Kaji Studio write what they report with `slog` or `log` there, 2 MB with one older file, and among it once for each reason why a computer cannot be reached. Nothing is sent anywhere.

## Alternatives considered

- **A page of its own when the daemon does not start, as alma has**: Kaji shows other computers too, and those go on while this one does not answer.
- **One file for app and daemon**: both rotate the file they write, and an app that outlives a daemon would lose lines.

## Consequences

- A phone or a browser still sees the log of a computer only while its daemon answers.
- Kaji and Kaji Studio write into the same `app.log` when they share a home; the line of each start names the version and the process.

## Verification

`TestLogOfTheApp` covers the file. The scenario `TestKajiLogsWithoutADaemon` starts the app where no daemon can start, opens the menu and reads the log.
