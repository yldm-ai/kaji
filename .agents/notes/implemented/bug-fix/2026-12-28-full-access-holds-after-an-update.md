# Agent Note: Full access chosen during a turn holds after an update

Status: implemented

## Problem

A harness keeps the permission mode it was started with. When the user chooses full access while a turn runs, `requestPermission` therefore allows what the agent still asks for, as long as the turn began in another mode. The daemon knew that mode only from the request it had built itself. After an update the new daemon built the request again from the stored session, whose mode was full access by then, took the turn for one that began in full access and showed every request to the user again. Sessions that run for hours meet an update nearly every hour.

## Decision

The agent worker outlives the daemon, so it keeps the mode of the latest turn a daemon started and says it when a daemon connects (`attachState.Mode`). `reattach` builds the requests of a surviving session with that mode. It covers the running turn, turns that Claude starts by itself and background work that asks after its turn.

## Alternatives considered

- Storing the mode with the session: another field in every hand-written encoder of the snapshot, for something only the worker needs to know.
- Allowing every request of a session in full access: at the time, a turn that began in full access was to go on asking for what the harness wants the user to decide. Since 2026-12-29 the adapters of Claude Code, Codex and Pi allow that too ([2026-12-27-everyapi-sessions-do-not-ask](2026-12-27-everyapi-sessions-do-not-ask.md)). The mode a turn began in still matters for a turn that began in plan mode, which goes on asking.

## Consequences

A worker that was started by an older version does not say its mode, and its turn asks as before until it ends.

The same change fixes a merge that was reported twice: when a session's link told of the merge first, the pull request kept the time of its last update. If that was before the watch began, the next read forgot it and reported the merge again (`Watcher.Merged`).

## Verification

`TestFullAccessChosenDuringATurnHoldsAcrossARestart` restarts a daemon with a worker that waits for a permission, for a turn that began in the default mode. `TestATurnThatBeganInFullAccessDoesNotAsk` covers one that began in full access. `TestMergeOfAnOldPullRequestIsReportedOnce` covers the merge.
