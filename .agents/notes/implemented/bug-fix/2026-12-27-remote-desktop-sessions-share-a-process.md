# Agent Note: The video sessions of a Mac share one process

Status: implemented

## Problem

The daemon started a process for each video session, since the encoders and FFmpeg run in it and a crash must not reach the daemon. macOS does not take that well (nsgo-dev/nsgo-remote#119): once a second process of the same program has captured the screen, a capture the first one starts gets no picture, without an error. With two devices on one Mac, the first one lost its picture when it picked another display, and could not cover the Mac's screens any more.

## Decision

- On a Mac the daemon runs one `kaji _remote-video` for all video sessions. The two talk over its stdin and stdout, which carry one smux stream per session and one on which the process says what each session ended with.
- Each session keeps an `nsgo-remote` host of its own in there, so both devices control the computer at once as before.
- A crash ends every session at once. The daemon names that end `protocol.RemoteDesktopRestarts`, and the app connects again by itself; the next session starts a new process. A process that ends within ten seconds of its start gives its own error instead, so nobody reconnects forever to one that cannot run.
- A session that failed is the last one its process gets: the next one may need a new process, as after the user allowed the capture of the screen. The sessions still in it go on.
- A process without a session waits 15 seconds for the next one, since a new process beside one that is ending can meet the same fault.
- The privacy screen is one for the process, as nsgo-remote has it. If the main thread no longer takes it away, the process ends itself within seconds, now with all sessions, which come back by themselves.
- When the daemon is gone, the process closes the pipes and ends after two seconds at the latest. Nobody is left to kill it then, and a session that waits for a slow client to read would keep it, and the capture of the screen, forever.
- On Linux and Windows each session keeps its own process, over the same protocol.

## Alternatives considered

- Trying the capture again: it helps a new process in some cases and an older one never.
- One nsgo-remote server for all sessions, which would capture and encode once: it lets one client control while the others watch, which is not what Kaji does.
- A listener on a socket instead of the pipes: other programs of the computer could reach it, and it would need a secret.

## Consequences

- New dependency `github.com/xtaci/smux` v1.5.63 (MIT), which carries the sessions over one pipe with a window for each, so that a slow client holds up nobody else.
- A Mac's sessions share the fate of one process. A session that hangs is left alone until the others are gone, and its process ends then.

## Verification

- `packages/daemon/screen/remotevideo` tests both ends with a real second process: sharing it, a failure, a crash, a hanging session, a client that reads nothing, the end of an idle process, and the end of a process whose daemon is gone while a session is idle, blocked or hanging.
- `TestRemoteDesktopSharedProcess` has two apps watch one computer with a real encoder. New pictures keep reaching each of them after the second one joins, after the first one picks another display, after the second one leaves and after it comes back, all from one process. Then the video process is killed: a new one starts, and both views come back by themselves. On an Apple M1 Max two viewers of an 800 by 500 test picture took 162 to 178 MB and 12 to 14 % of a core in one process, and 331 MB and 14 to 16 % in a process each.
- Not tried on a Mac whose real screen two devices watch, which is the case this is for.
