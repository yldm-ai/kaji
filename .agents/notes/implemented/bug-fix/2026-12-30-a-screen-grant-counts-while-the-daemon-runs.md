# Agent Note: A Screen Recording grant counts while the daemon runs

Status: implemented

## Problem

Somebody opened the remote desktop on a phone, was told to allow Screen Recording on the Mac, allowed it there, and was still refused. macOS answers a process that was refused once with the same refusal until that process ends (`CGPreflightScreenCaptureAccess`). An app is told to quit and open again; the daemon has no window that would say so, and it runs for days. The Accessibility grant has no such memory.

## Decision

- **A new process is asked when the daemon's own answer is no.** `kaji _screen-grant` prints what macOS says to it, and macOS counts it as the daemon, which started it. A refusal stands for three seconds, so that a phone that asks again and again starts few processes. A grant once seen stands until the daemon ends, as it does for any program.
- **Video needs nothing else.** Its sessions run in a worker (`kaji _remote-video`), which starts after the grant was seen and may record.
- **Pictures that the daemon takes itself come from `/usr/sbin/screencapture`** while its own answer is stale: those for sessions that operate the computer, and the stream of JPEGs for clients without video.
- **The refusals say what to do when Kaji is on in the list already.** macOS binds a grant to the signature of the program. When that has changed, the switch still shows as on and does nothing until the entry is removed and added again.

## Alternatives considered

- **Restarting the daemon in place when the grant appears**: every capture works again without a second way to take a picture. It interrupts whatever runs at that moment, for somebody who only wanted to look at the screen.
- **Asking the user to restart the daemon**: the phone cannot tell a stale refusal from a real one without asking a new process, and by then the answer is known.
- **Leaving it to the next update**, which replaces the process: that takes hours or days, and nobody would connect the two.

## Consequences

- While the grant is missing, a status takes the start of a process longer, at most every three seconds.
- `screencapture` takes about a tenth of a second for a picture, so the JPEG stream is slower until the daemon starts anew.
- Kaji cannot see that an entry in System Settings belongs to another signature. It only says so as a possibility.

## Verification

- `TestScreenGrantIsSeenWhileTheDaemonRuns` covers a grant that comes while the daemon runs and questions at the same time; `TestAGrantThatOnlyANewProcessSeesCounts` runs a program as the CLI on a Mac.
- By hand on a Mac whose daemon had been refused 33 times: after the grant its own answer stayed no, a new process of it was told yes, and `screencapture` started by the daemon took a picture with the windows.
