# Agent Note: A scheduled run and a workflow go on when their session does

Status: implemented

## Problem

A session goes on by itself in three cases: it stopped at a usage limit and continues at the reset, an update of the daemon ended its turn and the next daemon continues it, or it ended its turn to wait for its subagents, its swarm or a lock, whose end wakes it (`SessionSnapshot.WaitingOn`). What had started the session did not know.

- A schedule's run was called interrupted when the daemon restarted while its session waited for the reset, or while its turn was to go on. The slot was free, so the next round could start a second session beside the first. A one-time schedule was over although its work was not.
- A workflow failed at a usage limit, while its session finished the work hours later for nobody. After an update a step failed, and a state took what the session had said until then for its result.
- A run or a step whose session split its work was over with "I started three subagents". A schedule delivered that as its answer, and with "Archive when done" archived the session and its worktree while the subagents worked. The next step of a workflow began without their results.
- A closing daemon ends the programs of the agents. Those turns failed in it, so for each update a schedule, a workflow, a board, a goal, a parent session and the phone could hear of a failure that was none.

## Decision

**`Manager.GoesOn` and `Manager.WaitForWork` say what the end of the work is** (`packages/daemon/agents/session/goes_on.go`). They look through the wait for a reset, the wait for subagents and the gap of a restart. Schedules and both kinds of workflow use them at the start of the daemon and while they wait. `StopWork` ends a turn or the wait for a reset, so a run that reaches its time limit leaves nothing behind that starts later.

**A round of a schedule that writes into a session, or to a bot, is over with its turn** (`WaitForTurn`). That session has work of its own, and a round can be there to ask every five minutes how far its subagents are; it would block itself. Only a session that a run or a step made for itself is followed through its subagents.

**Work stopped during such a wait is canceled**, although its last turn ended well: the time limit, Stop and the end of a workflow all reach the subagents, and what the session said before is no result.

**A turn that a closing daemon cuts is left as it is** (`leaveCutTurn`). The session stays at work in the database, as it does when its agent runs in a worker process of its own. The next daemon ends the turn and starts the next one. Nobody hears of an end in between. A turn that somebody stops while the daemon closes is over, and is not continued.

**A turn nobody goes on with still counts as interrupted**, for a state of a workflow too. That is the case after a crash, since only a daemon that closes marks its sessions.

**An interrupted run is the last run of its schedule**, which shows it.

## Alternatives considered

- **Adopt the session in a new run**, as a schedule does with a session it targets: two entries for one piece of work, and the limit on the number of runs counts it twice.
- **Let each caller ask for the usage limit and the mark of the restart**: schedules did that for the limit. Workflows forgot it, and the next caller would too.
- **Follow only the subagents that the round started, also in a session that is written to**: what a session waits for does not say which operation it belongs to, and a bot's answer would come hours late without a word in between.
- **Keep the failure of a turn that the closing daemon cut and take it back at the next start**: a notification on a phone cannot be taken back.

## Consequences

- The time limit of a run starts again only once its session got its next turn. The time without a daemon counts, so a run that used up its limit meanwhile is stopped then.
- The same holds for a step of a workflow: its limit counts from the moment the step began, which the run keeps. A gate that the next daemon opens again keeps its time too, so a gate whose time ran out meanwhile is over at once. Both had started again with every restart, and only the limit of a whole run had not.
- A step of a workflow without a time limit waits for the reset of its usage limit, which can be hours or days away.
- A run or a step without a time limit takes as long as the subagents of its session, and holds its slot that long.
- A daemon that ends without closing, as after a crash, still leaves interrupted runs.

## Verification

`close_hold_test.go` in the package `session` cuts and stops turns while a daemon closes. `restart_runs_test.go` in the packages `schedule` and `workflows` restarts the daemon during a usage limit and during a turn. `subagents_test.go` in both packages has a session that starts a subagent, and `waiting_test.go` in `session` covers the wait and its stop. The tests there named `...AcrossARestart` start a second daemon an hour into a gate and into a session step with a limit of ten minutes. All of them failed before.
