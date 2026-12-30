# Agent Note: A scheduled run and a workflow go on when their session does

Status: implemented

## Problem

A session goes on by itself in two cases: it stopped at a usage limit and continues at the reset, or an update of the daemon ended its turn and the next daemon continues it. What had started the session did not know.

- A schedule's run was called interrupted when the daemon restarted while its session waited for the reset, or while its turn was to go on. The slot was free, so the next round could start a second session beside the first. A one-time schedule was over although its work was not.
- A workflow failed at a usage limit, while its session finished the work hours later for nobody. After an update a step failed, and a state took what the session had said until then for its result.
- A closing daemon ends the programs of the agents. Those turns failed in it, so for each update a schedule, a workflow, a board, a goal, a parent session and the phone could hear of a failure that was none.

## Decision

**`Manager.GoesOn` and `Manager.WaitForWork` say what the end of the work is** (`packages/daemon/agents/session/goes_on.go`). They look through the wait for a reset and the gap of a restart. Schedules and both kinds of workflow use them at the start of the daemon and while they wait. `StopWork` ends a turn or the wait for a reset, so a run that reaches its time limit leaves nothing behind that starts later.

**A turn that a closing daemon cuts is left as it is** (`leaveCutTurn`). The session stays at work in the database, as it does when its agent runs in a worker process of its own. The next daemon ends the turn and starts the next one. Nobody hears of an end in between. A turn that somebody stops while the daemon closes is over, and is not continued.

**A turn nobody goes on with still counts as interrupted**, for a state of a workflow too. That is the case after a crash, since only a daemon that closes marks its sessions.

**An interrupted run is the last run of its schedule**, which shows it.

## Alternatives considered

- **Adopt the session in a new run**, as a schedule does with a session it targets: two entries for one piece of work, and the limit on the number of runs counts it twice.
- **Let each caller ask for the usage limit and the mark of the restart**: schedules did that for the limit. Workflows forgot it, and the next caller would too.
- **Keep the failure of a turn that the closing daemon cut and take it back at the next start**: a notification on a phone cannot be taken back.

## Consequences

- The time limit of a run starts again only once its session got its next turn. The time without a daemon counts, so a run that used up its limit meanwhile is stopped then.
- A step of a workflow without a time limit waits for the reset of its usage limit, which can be hours or days away.
- A daemon that ends without closing, as after a crash, still leaves interrupted runs.

## Verification

`close_hold_test.go` in the package `session` cuts and stops turns while a daemon closes. `restart_runs_test.go` in the packages `schedule` and `workflows` restarts the daemon during a usage limit and during a turn. All of them failed before.
