# Agent Note: A stopped group stays stopped

Status: implemented

## Problem

- Stop in a group ended only the bots that were writing. One that waited for a session it had started, or for a usage limit to reset, went on: the session worked to its end and the limit led to a new turn. The button did not even show for such a bot.
- A reply that names another bot reads whether the group was stopped, and the wake that follows read it anew. A stop in between was lost, so the other bot started after it.
- The last tool call of a bot can still be on its way when it is stopped. A message it posted to the group then woke other bots.

## Decision

- Stop ends for each bot of the group what a stop in its own session ends: its turn, what it started and what it waits for. The button shows as long as there is one of these.
- A wake belongs to the run of the group that its message was written in, and is void once the group was stopped after that.
- A session that was stopped cannot post to a group until somebody speaks to it, as it cannot start a session or write to one.
- The stop goes over the bots twice, because a bot can wake another one after the group was stopped and before the stop has reached it.
- Clearing or deleting a group and taking a bot out of one end the work of the bots in the same way.

## Alternatives considered

- **Hold the lock of the wakes during a stop**: a wake creates sessions and can take seconds, and the stop would wait for it.
- **Let the late message through and wake nobody**: the group would show a request to a bot that never answers.

## Consequences

- What a bot of the group started ends with Stop, also when it was useful by itself. It can be continued from its own session.

## Verification

- `TestStoppingAGroupStopsAHelper`, `TestAStopVoidsAWakeOnItsWay` and `TestAStoppedBotWakesNobodyWithItsTool` in `packages/daemon/automation/bots`, `TestGroupCanStop` in `apps/internal/state`.
