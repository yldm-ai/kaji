# Agent Note: Whoever waits for a session follows a message sent now

Status: implemented

## Problem

Sending a queued message now stops the running turn so that the message runs in its place. The session stays at work, but everything that waited for it took the stopped turn for the end: `kaji wait` and `kaji run` said "The session was stopped before it finished" with exit code 1, a run of a schedule was recorded as failed, and the step of a workflow failed and with it the steps behind it. A message that another session sends to interrupt the turn did the same. Somebody who corrected the agent of a scheduled run broke that run.

## Decision

**A turn that was stopped to make room for the next message is not the end of the work.** `finishTurn` notes this in `lastTurnReplaced`, and `Manager.waitForFinish` goes on with the turn of that message, as it does after an overflow of the context window or a switch to the backup model. All waits are built on it: `WaitForFinish`, `WaitForQueuedMessage`, `WaitForTurn` and `WaitForWork`.

**It counts only when the next message really starts.** When a cost cap, a budget or a hold keeps the message in the queue, the wait ends with the stopped turn.

**A stop still ends the wait**, also while messages are queued, because the session then rests until somebody speaks to it.

**A prompt that a plugin drops ends the wait too.** The queue goes on behind it, but that is other work, and its answer must not be taken for the one to the dropped prompt.

## Alternatives considered

- **Wait until the queue is empty**: a session that people write to all the time would never be finished for a schedule, and the answer to the prompt of a turn that ended by itself is there already.
- **Repeat the wait in each caller**, by looking whether the session runs again: between the two turns it reads as idle, so each of them would need to know of the handover, and schedules, workflows, the CLI and the MCP tools would each have to do it.

## Consequences

- The result of a run, a step or a wait is the answer to the message that was sent now, not that to the first prompt.
- The time limit of a run or a step covers both turns.
