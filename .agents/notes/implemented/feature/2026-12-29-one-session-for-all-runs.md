# Agent Note: One session for all runs

Status: implemented

## Problem

A schedule started a new session for each run, or prompted a session that existed already. For a digest or a watch, where each run should know what the last one said, the session had to be made by hand first, and the schedule ended when that session was archived.

## Decision

`Schedule.KeepSession` makes all runs share one session. The first run creates it as for any new-session schedule and the daemon records it in `KeptSessionID`; later runs prompt it. The form has it as a third choice under Target, `kaji schedule create` and `update` have `--keep-session`, and `create_schedule` has `keepSession`.

- **A run that finds its session behaves like one for an existing session**: it waits while the session works or the user writes in it.
- **The schedule outlives its session.** When the session was archived or deleted, the next run creates another one.
- **Another setup starts another session**: provider, model, mode, thinking level, profile, directory or isolation. A new name, prompt or cadence does not.
- **An older daemon would drop the choice without a word**, so the form offers it and the command line takes it only with `ServerFeatures.ScheduleKeepSession`.
- **It is never archived by a run**, so archiving on finish is not offered with it, and a quiet run leaves the session where it is.
- **Clean-up leaves the session and its worktree alone** while the schedule may still run.
- **A failed pre-run command is told by the schedule only**, as for a new session per run. With the session a user chose, that session tells it instead.
- **`Schedule.SessionInUse` is the session the next run goes on in**, chosen or kept. Clean-up, the inbox and the schedules in a workspace's header read it, while `TargetsSession` still means one that the user chose.

## Alternatives considered

- **Creating the session when the schedule is saved and storing it as the target**, as alma does: the session is there before it has anything to say, and archiving it ends the schedule.

## Consequences

The session grows with every run. Compaction handles that as in any other long session.
