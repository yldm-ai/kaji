# Agent Note: A goal goes on after an update of the daemon

Status: implemented

## Problem

A goal works for hours without anybody, and the daemon is replaced several times on such a day. Each update paused every active goal:

- An update waits for the end of the turns and holds the goal's next one. The new daemon paused the goal before it looked at what was held, and then had nothing to start.
- A turn that the update did cut went on, but its goal was paused, so the work ended with that one turn.

A goal, like any other session, also lost its continuation at the reset of a usage limit when the prompt could not be sent at that moment, because it was being copied to another host. The wait was over by then, and nothing said so.

## Decision

**A goal is paused at the start of the daemon only when nobody goes on with its turn.** It stays active when its turn lives on in a worker process, when the closing daemon marked the turn to be continued, and when the next turn was only held.

**The turn that continues a cut goal turn is the same goal turn.** It takes over the run ID of the goal and does not count again, as the continuation at a usage limit does. A turn in which the agent had done nothing gets its directive once more instead of the text that asks it to go on.

**A continuation at the reset that cannot be sent is tried again every 30 seconds**, and the session waits for its limit until then. Whoever waits for the session, such as a schedule, waits on.

## Alternatives considered

- **Resume every paused goal at the start of the daemon**: a goal that the user paused would start too, and after a crash a goal could cut down the daemon again and again.
- **Start a new goal turn after a cut one**: it counts against the limit of turns that the user set, and the agent gets the objective again in the middle of its work.
- **Report a continuation that failed as the end of the work**: the copy is made soon, and nobody is there at night to press a button.

## Consequences

- After a crash a goal is paused as before. The turn that was at work can be the reason of the crash.
- A session that was moved to another host does not try again here.

## Verification

`goal_restart_test.go` starts a daemon on what an update left behind: between two turns, during a turn and before a turn began. It also lets a limit reset while the session is copied. A full disk does not stop a continuation: the agent gets the prompt, only the row in the conversation is missing. `TestGoalPausesAfterRestart` still holds for a crash.
