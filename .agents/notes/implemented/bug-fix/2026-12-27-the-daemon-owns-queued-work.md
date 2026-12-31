# Agent Note: The daemon owns queued work

Status: implemented

## Problem

Twice on 2026-12-27 `kaji run --on auto` waited for a new cloud node, the node became ready, and nothing started there. The caller had a time limit of its own and gave up with "context canceled" while the machine was still being set up. Neither `kaji tasks` nor the digest had ever shown the work, so it looked as if it had never been given out.

Two decisions met there. [Dispatched work outlives its daemon](2026-12-26-dispatched-work-outlives-its-daemon.md) made the open request the queue, so the work ended with its client. And `kaji run` asked only for a workspace and created the session itself afterwards. The daemon knew no prompt while it looked for a host, and [the task ledger](../architecture/2026-12-26-task-ledger.md) records only work that comes with a session.

## Decision

- **Work with a session belongs to the daemon from the moment it is accepted.** `placementQueue` runs it apart from the request. A client waits for the outcome, and may leave, or come back under the same key and get the news from there on. This holds for every caller of `placeWorkspace`: the CLI, the app, `create_session` with `server_id: auto` and `control register`.
- **The queue is stored** in the table `placement_queue` until the work has started or failed. The next daemon takes it up under the same key, so the [receipts](2026-12-26-dispatched-work-outlives-its-daemon.md) still keep it from starting twice. What fails because the daemon stops is not recorded as a failure.
- **The daemon that was asked has the queue**, also when [the control computer](../architecture/2026-12-27-one-control-computer.md) chooses the host. The control computer only answers `placement.place.request`, which the asking daemon repeats after a lost link or a restart of either, and its news about the wait goes over the link to whoever waits there. After its own start a daemon waits up to two minutes for the link to the control computer before it goes on, because it would start the work itself without one.
- **`kaji run --on auto` sends the whole run**, session and prompt, with the request for the workspace. It is therefore a `queued` task before a host is looked for.
- **`kaji run --on auto --no-wait` leaves work that has to wait.** `placement.update` carries the task of work that the daemon owns, and `starting` once a host is found. The command returns with the status `queued` and the task at the first news of a wait: a clone, a cloud node or hosts without room. Work that finds a host at once is still answered with its session, which scripts read, because that takes no longer than any other run in a new worktree. Work with an environment comes without a task there, because the next daemon could not go on with it, so the command stays and says why.
- **The wait for room begins again when a cloud node comes up** during it. The limit for a busy host is 5 minutes and a node takes longer than that to come up, so a node that was still busy with its own setup made the work fail as soon as it no longer counted as on its way.
- **An environment travels with the work, but not to the disk.** `SessionConfig.Env` is kept in memory only. Work that has one survives its client and not its daemon, and is then recorded as failed. It no longer ties the work to this host, as `kaji run --env` never did.

## Alternatives considered

- **Keep the request as the queue and record the task only**: the smallest change. The task would be visible, and would still fail whenever a caller with a time limit leaves.
- **Keep the queue in memory**: no table. Releases replace the daemon several times a day, and work without a client would vanish with it, which is the same bug again.
- **Tie the work to its client unless `--no-wait` is given**: Ctrl+C would still withdraw it. A caller that runs into its time limit cannot be told from one that changed its mind, and losing work is worse than starting it.
- **Let `--no-wait` always answer with the task**: one answer for every case. Every script that reads `sessionId` from it would break, also where a host is free.
- **Let `--no-wait` give up after a few seconds**: it needs nothing from the daemon, and whether a script gets a session or a task would depend on how loaded the computer is.

## Consequences

- Work whose client is gone still starts, and can still ask for a cloud node within the budget of the pool. Nothing withdraws it while it is queued. It fails by itself after the limits of placement, 30 minutes while a node is on its way.
- After a restart these limits begin anew.
- `kaji run --on auto` with `--image` or `--file` still depends on the command until a host is chosen, because the files are uploaded into the worktree there. It says so.
- A request for a workspace without a session, as an older CLI sends it for `kaji run`, still ends with its client. When it waits at the control computer, `placement.give_up.request` ends the wait there. A run never sends it because its client left.
- The prompt of queued work is in the database until it starts. A copy of the database for another computer leaves the queue out.

## Verification

`TestQueuedWorkStartsOnANewNodeWithoutItsClient` in `packages/daemon/server` rebuilds the case of that day with a pool that makes a node. `TestQueuedWorkSurvivesARestartWithoutItsClient` replaces the daemon after the client left, `TestCLIQueuedRunIsATask` in `apps/cli` reads the task of a waiting `kaji run`, and `TestCLINoWaitLeavesAQueuedRun` finds the work that `--no-wait` left. `TestCLINoWaitStaysWithAnEnvironment` sees the command wait with `--env`.
