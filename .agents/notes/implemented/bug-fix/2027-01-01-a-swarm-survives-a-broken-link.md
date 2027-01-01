# Agent Note: A broken link neither loses a swarm's worker nor starts it twice

Status: implemented

## Problem

The daemon that leads a swarm creates the worktree and the session of a worker on another host with two requests. Neither could be repeated. When the link broke before an answer came, as in every update of that host, the task was reported as failed although its session could be at work there. Nobody followed that session any more: it spent money outside the budget of the swarm, its commits were not fetched, and the order to clean up went over the same broken link. A link that broke during the creation of the worktree also took the host out of the swarm until its end, and with the only host the task failed.

Work that [placement](2026-12-26-dispatched-work-outlives-its-daemon.md) sends to a host had been safe from this for days. The swarm had its own way to the hosts and did not get that change.

## Decision

- **Both creations carry an idempotency key and are sent again** for 30 seconds while the link is down (`swarmRound.callKeyed`). The host answers a repeated one with its first result.
- **A worker whose host still has not answered is followed like one that started** (`SwarmTaskSent`). The one who follows it can tell: a host that knows the session has the worker, and its budget and commits count as usual.
- **A host that does not know the session never got it, and the task gets a new worker**, which counts as a retry. `FinishSubscription.Unconfirmed` keeps this apart from a session that was there and was deleted, which ends the task. It is set before the host is asked, so it also holds when the leading daemon stops at that moment.
- **A lost link takes a host out of one round only.** An error that the host itself gives still takes it out for the rest of the swarm.

## Alternatives considered

- **Start the task elsewhere at once**: no wait. The first worker may be at work, and both would then change the same thing and cost twice.
- **Put the task back into the queue as if it had never been sent**: no new state. The next round could choose another host while the first one works, and the session there would have no one who stops it.
- **Give swarm tasks to the placement of the control computer**: one way for all work, with its keys, receipts and reservations. It is the better structure, but a swarm also pauses workers, pins hosts and counts the requests of its tasks, which placement does not know.

## Consequences

- A round waits up to 30 seconds longer for a host that is gone, and no other task of that swarm gets a worker meanwhile.
- A host that stays away is given up after the same time as one that is lost during the work, and only then another worker starts.
- A worktree whose creation was never answered can stay on the host without a session. Nothing was done in it.

## Verification

`TestSwarmStartsOneWorkerOverABrokenLink` breaks the link before and after each of the two creations, for a moment and for longer than the requests are repeated, and counts the workers.
