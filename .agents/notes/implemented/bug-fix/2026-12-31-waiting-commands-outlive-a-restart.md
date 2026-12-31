# Agent Note: A command that waits for a session goes on with the next daemon

Status: implemented

## Problem

Every update replaces the daemon, and a session whose turn the old daemon had to cut goes on in the next one. The chat of `kaji attach` and the start of `kaji run` came back after that. Everything else that waits for a session ended with a raw WebSocket error and exit code 1 while the session went on: `kaji wait`, `kaji send`, `kaji session side-chat`, the wait of `kaji run`, `kaji logs --follow` and `kaji attach --plain`. A script took finished work for failed.

A second gap showed once they reconnected. A daemon keeps only in memory how a turn ended, so in the next one `kaji wait` for a session that was stopped, or whose daemon had crashed, printed an empty answer with exit code 0.

## Decision

**`runConn` is the connection of every command that waits for a session** (`apps/cli/internal/sessioncmd/resend.go`). `goOn` repeats the wait over a new connection each time the connection ends under it. It says so once on standard error, reads the session again, and has the writer of the timeline catch up with the rows of the gap (`sinceGap`, `catchUp`).

**It gives up after two minutes without a daemon** (`cmdutil.DaemonReturn`), or at the command's own time limit when that comes first, and at once when the next daemon speaks another version of the protocol. A connection has to last 30 seconds before the next break counts as a new outage, so a daemon that drops every connection does not hold a command for good.

**`Manager.WaitForQueuedMessage`, which serves the request, waits for the turn that goes on** before it looks at the session. Otherwise a command that comes back quickly finds an idle session between the two turns and reports an answer that is not there.

**How a turn ended is read from the conversation** when this daemon has run none (`lastTurnCut`): a row `TimelineTurnInterrupted` after the last answer means that it was cut. The command then ends with exit code 1 and says whether somebody stopped it or Kaji quit unexpectedly.

## Alternatives considered

- **Reconnect inside `packages/client`**: a request that changes something must not be sent twice without a key, and only the command knows which of its requests are safe and which events it missed.
- **End with a hint to run `kaji wait` again**, as the commands did: a person can follow it, a script or an agent that waits for its child cannot.
- **Keep the outcome of the last turn in the session's record**: the conversation has it already, and a second place could contradict it.
- **Use `lastTurnCut` in every wait**: schedules and workflows tell an interrupted session from a stopped one by other means (`WaitForWork`), and would call the one the other.

## Consequences

- `kaji logs --follow` on a daemon that is stopped for good ends two minutes later instead of at once.
- After a restart the commands print the sessions' answer to the message that told it to go on, which is the last one of the same work.

## Verification

`lost_daemon_test.go` in `apps/cli` drops the connection under each of the commands and has the next one answer. `close_hold_test.go` and `turn_end_test.go` in `packages/daemon/agents/session` ask the next daemon before and after the turn that goes on. All of them failed before. Each command was also run against a daemon that `kaji daemon restart` replaced, that was killed, and that was stopped for good.
