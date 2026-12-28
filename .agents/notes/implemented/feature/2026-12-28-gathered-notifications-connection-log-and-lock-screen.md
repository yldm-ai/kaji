# Agent Note: Finishes come gathered, the phone keeps a connection log, and the widget is on the Lock Screen

Status: implemented

## Problem

Someone who runs many sessions gets a notification for each that finishes, and could only turn them all off. When a phone does not reach its computer, the computer's own log says nothing about it, and the phone showed only the last reason. The widget was on the Home Screen alone.

## Decision

- "Gather what finished" is a setting of this device: at once, every 15 minutes or every hour. The first finish of an interval hands the system one notification for its end, and each further finish replaces it with one about all of them. Requests, questions and errors never wait. A finish read elsewhere leaves the notification again.
- The setting shows where the system takes notifications for later. The system shows a gathered one also when the app was suspended or ended meanwhile, with the system's sound or a built-in one, not a file of the user's, which only the running app can play.
- System Diagnostics on the phone lists what the connection went through since the app started: states, reasons of failures, the app's way to the background and back, and the network. The last ten minutes, the last hour or all of it goes to another app as a file. The same event repeated is one line with a count.
- The widget comes in the Lock Screen's three sizes: the first session with its state, a count with the most urgent state's symbol, and a line above the clock. Once the content is stale the count is a dash, as there is no room for its time.

## Alternatives considered

- Gathering in the daemon: each device has its own choice, and a phone out of reach would get nothing at the end of the interval.
- Gathering everything: a request that waits an hour stops the work.
- A log written to a file: it would keep addresses on the phone for the few times someone needs it. A fault is reported while the app runs.

## Consequences

- The log is gone when the system ends the app. It names no computer, but a reason says what the system said, and that can hold an address, which the user sees before sharing.
- While the phone suspends Kaji no finish reaches it, so the gathered notification holds those that came before that.

## Verification

- `TestFinishesAreGathered`, `TestFinishesComeAtOnce`, `TestConnLog`, `TestDiagnosticsSayWhyTheComputerIsAway` and `TestLockScreenWidgets`.
