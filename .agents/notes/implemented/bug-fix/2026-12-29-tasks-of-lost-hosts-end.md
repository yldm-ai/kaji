# Agent Note: Tasks of lost hosts end, and only what can be answered needs input

Status: implemented

## Problem

The ledger said that 17 tasks need input, many of them on cloud nodes that were gone, and nothing could clear them. The control computer [copies the records of its hosts](../architecture/2026-12-26-task-ledger.md), and only the host of a record changes it. When a cloud node is destroyed or a host is removed, its last copy stays `needs-input` or `running` for good. `tasks archive` refused such a task, because it has a session, and named the session, which no longer exists.

The list `needsInput` of the digest and the status kept the sessions of offline hosts too. No answer reaches those, and a digest that is never empty of waits was sent every hour.

## Decision

- **A task ends when its host is gone.** At startup (right after `reconcile`) and every 5 minutes thereafter, the control computer looks for tasks whose host is no longer in the fleet: both tasks that have not ended and `failed` tasks older than `archive_failed_after` (when enabled). It archives them with the event `task.host_lost`. For tasks that had not ended, `failure` says why and what the task waited for; for already-`failed` tasks, the original `failure` reason is preserved (falling back to the lost-host reason only when empty). The outcome is `failed`, or `done` when its pull requests are merged and none is open. A task that is only planned stays as it is: it waits for a person and not for its host.
- **A cloud node that is up but has not answered for an hour counts as gone.** One that is stopped for the budget, or starts again, does not: it goes on with its work. Other computers sleep and come back, so their tasks stay.
- **A host that comes back is right.** Only the copy was changed. The control computer reads all records of a host again when it had ended one of them, because their revisions did not change. A wrong guess therefore costs nothing.
- **What waits on an offline host is not in the lists of what needs input**: `needsInput` of digest and status, the count of `needs-input`, and `tasks list --status needs-input`. `outOfReach` counts them, and `--host` lists them. The [inbox](../feature/2026-12-26-status-page-explains-the-fleet.md) left them out already.
- **`tasks archive` clears by hand** what has not ended on an offline host, and everything of one that is gone.

## Alternatives considered

- **Start the task again on another host**: the work would get done without a person. The conversation, the worktree and the answers so far were on the lost host, and the ledger has only the first 280 characters of the prompt. A second start could repeat what the first one pushed. The record names the branch and pull requests, from which somebody can go on.
- **Move the sessions away before a node is destroyed**: nothing would be lost. A node is only destroyed when it is idle and all is pushed, or by force, and one that fails cannot be asked. It would not help the tasks that are stuck today either.
- **End the tasks of every host that is offline for an hour**: one rule for all. A laptop would lose its tasks each night and get them back each morning, each time as news in the digest.
- **Have the cloud manager end the tasks when it destroys a node**: at once and with the exact reason. It misses removed hosts, a daemon that stops in between, and all records from before.
- **A status of its own for lost tasks**: says exactly what happened. Every client that knows the six statuses would have to learn it, and `archived` already means that the session is no longer there.

## Consequences

- A question on a sleeping laptop is missing from `needsInput` until it is back. `host.offline` tells of the host, and the sessions stay in `control sessions`.
- Records left by hosts that are long gone (including overdue `failed` records once `archive_failed_after` elapses) settle at startup and every 5 minutes on the control computer.
- `failed` can be wrong for a task whose work was pushed without a merged pull request. The reason says that the host was lost.
- A task that was put away by hand while its host was offline returns with the host.

## Verification

`task_ledger_lost_test.go` in `packages/daemon/server` takes a host with a question offline, back and out of the fleet, and settles records from lost hosts including overdue and recent `failed` records and `archive_failed_after=off`. `TestCloudNodeJoinsPlacement` destroys a node with a running task and checks the hour without an answer.
