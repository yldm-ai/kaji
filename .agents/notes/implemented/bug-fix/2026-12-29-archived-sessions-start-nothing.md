# Agent Note: Archived sessions start nothing by themselves

Status: implemented

## Problem

A prompt can wait in a session's queue for the end of a restart hold or for the next day's budget of automations. Both ends went over the sessions without looking at `Archived`, so a session that was archived meanwhile started an agent. Its worktree could be deleted by then, or be deleted under the agent. The other ways in which the daemon goes on by itself, such as the reset of a usage limit or a message for later, leave archived sessions alone.

## Decision

`resumeHeld` (`packages/daemon/session/restart_hold.go`) and `resumeAutomation` (`packages/daemon/session/day_budget.go`) skip an archived session and leave in place what says that it waits: the row in `restart_held_sessions`, or the stop of kind `protocol.LimitDay`. The prompt stays in the queue.

When `Manager.archive` or `Manager.Reload` brings a session back, `resumeUnarchived` starts what still waits, unless the hold or the used-up budget is still in effect. Then their end starts it as usual. A new way to start queued prompts later must skip archived sessions too, and must be taken up in `resumeUnarchived`.

## Alternatives considered

- **Empty the queue on archive**: nothing could start any more, and no record would be needed. Undoing an archive would then lose what the user wrote.
- **Start the queue of every session that comes back**: this needs no record either. A queue also waits after the user stopped a turn or a turn failed, and undoing an archive must not start those prompts.

## Consequences

- No agent starts in a worktree that was given up, and undoing an archive loses no prompt.
- A row in `restart_held_sessions` can stay as long as its session is archived. The next daemon reads it at its start and writes it again.
- A prompt that somebody sends to an archived session during a restart hold waits until the session comes back. Without a hold it starts at once.

## Verification

`TestRestartHoldStartsNothingInAnArchivedSession`, `TestReloadOfAnArchivedSessionStartsTheHeldPrompt`, `TestRestartHoldOutlivesAnUndoneArchive` and `TestTheNextDayLeavesArchivedSessionsAlone` in `packages/daemon/session`.
