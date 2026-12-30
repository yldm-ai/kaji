# Agent Note: A closing daemon starts no turn

Status: implemented

## Problem

A daemon that closed went on starting turns. The end of one turn took the next prompt off the queue and ran it in the daemon that was about to end, so after a few quick restarts prompts were cut short, left in the queue with nobody to start them, or answered only with the word that the daemon had restarted. The end of a worker process had gaps of its own: a turn whose outcome had arrived but was not applied yet failed, its error did not say why the worker ended, and an idle worker whose agent program ended without a daemon stayed for up to seven days.

## Decision

`Daemon.Close` calls `HoldTurnsForClose` (`packages/daemon/agents/session/restart_hold.go`) before `CaptureRunningForRestart`. From then on every prompt waits in its session's queue, as it does under the hold of an update restart, but nothing releases this hold. The call returns once each prompt that was on its way is in a queue or on the timeline, or after five seconds.

- `beginStart` counts the prompts on their way, and `handover` marks one between the queue and its turn. A new path that takes a prompt off a queue must be covered by one of the two.
- A session that waits for its worker's past events notes only in memory that it holds prompts. The closing daemon writes that to the store.
- `ResumeRecoveredSessions` looks at the turn the previous daemon left. With no row but its prompt, the turn had not begun: the prompt is sent again and its first row is retired. A message of another session or a plugin keeps its row and is passed on in a new prompt. Any other turn gets the continuation prompt. All of them go ahead of the queue.
- A prompt in the daemon's own words has `GoOn` on its request, its place in the queue and its row, and clients show one line in its place. It stays a `user_message`, so rewind, checkpoints and the look for an unanswered prompt treat it as before, and older clients show its text. The prompt of the user that is sent again has no such mark. The prompts after a raised limit and after a move to another computer have it too.
- A turn that ends well after the closing daemon marked its session drops the mark, so the next daemon does not continue finished work.
- The daemon writes down how the turns that end with it ended before it closes the store: what they used, where their agent was and the messages the agent did not get. `WaitForCutTurns` waits for that for at most three seconds, since whoever stops or replaces the daemon waits for it as well. `CutTurnsForClose` ends the turns of agents that run in the daemon and do not end with their provider. It leaves a turn whose agent has no prompt yet, which would otherwise count as begun. Turns in workers are let go of before and return at once, or are not counted (`ResumeAutonomousTurn`).
- `agentworker` never runs a turn inside a closing daemon. It returns `ErrTurnDetached`, which leaves the turn to the next one.

When the connection to a worker ends, `client.end` first lets the events that already arrived be applied, for at most five seconds. A turn without an outcome then fails with the line of the worker's log that says why it ended (`lastWords`). A worker without a daemon counts as idle when its log holds only entries that nobody has to receive (`entry.awaited`).

`Store.AddProject` looks for the path and saves under one lock, so workspaces created at once in a new project share the project.

## Alternatives considered

- **Let the closing daemon finish its queue**: no prompt would wait for the next daemon. The time a daemon has to close is bounded, and turns are not.
- **Wait for the turns without ending them**: it stops nothing that might still end well. A turn takes minutes, so nearly every one would use up the wait and lose its usage all the same.
- **Let the next daemon count what a cut turn used**: the close would not have to wait. Only the daemon that ran the turn has heard the usage, and writing it down on every report costs a write for each step of an agent.
- **Always send the continuation prompt**: it needs no look at the timeline. An agent that never received the prompt cannot continue it.
- **Always send the prompt again**: this is just as simple. A turn that had begun may have changed files or run commands, and would do so twice.
- **A row type of its own for the daemon's prompts**, as `usage_resumed` has: no client could mistake it. Every place that looks for the prompt of a turn would have to learn it, and older clients would show nothing.
- **`ON CONFLICT(path)` in `SaveProject`**: the database would settle the race. The row would take the ID of the last caller, while workspaces already refer to the first.

## Consequences

- Prompts reach the agent once and in order, however often the daemon restarts.
- Closing can take up to five seconds longer when a prompt is stuck on its way, such as in a slow checkpoint.
- A turn that began but had shown nothing when the daemon ended runs again from its prompt.
- The last line a worker printed shows in the session's error, also when it is not the cause, as after a kill by the system.

## Verification

`close_turns_test.go` in `server` closes a daemon under a running turn and looks at the usage history of the next one, and under a turn that never returns. `went_on_test.go` looks at which prompt after a restart carries the mark. `close_hold_test.go` cuts turns before they begin and closes a daemon that holds prompts. `load_test.go` in `agentworker` runs eight sessions with four waiting prompts each through four restarts, kills an idle worker's agent program and makes a worker crash. `lost_outcome_test.go` ends a worker right after it reported an outcome. `add_project_test.go` and `TestWorkspacesCreatedAtOnceShareTheirNewProject` cover the project.
