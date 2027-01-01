# Agent Note: A stopped cloud node is not forgotten

Status: implemented

## Problem

An audit of how the pool gives its nodes back found three states that nothing ended:

- **A stopped node whose machine was deleted.** Only a ready node was compared with the provider's list. The adapters of AWS, Google Cloud and Azure start a machine that does not exist without an error, so the node became `booting`, counted with its full price, failed, and began again every 5 minutes. The daily budget and `hourly_cap_usd` paid for a machine that was not there, which can keep the pool from making one that is.
- **A pool node that was shut down from inside or at the provider.** It did not answer, which counts as "may be working", and the provider still listed it. It stayed `ready` with its full price for good, and its unsaved work was out of reach.
- **Failed nodes of the pool.** The pool tries an account again every 10 minutes, and each failure left a record until somebody dismissed it. Nobody does that for a node that nobody asked for.

## Decision

- **Whatever state a prepared node waits in, the provider is asked about its machine** (`Manager.lookUp`), at most every 5 minutes: while it does not answer, while it is stopped, and after it could not be started again. Two answers in a row are needed, as before for a ready node.
- **A machine that is gone ends the node**, with the same failure as for a ready one. Nothing is lost by that: its disk went with it.
- **A node of the pool whose machine is off becomes `paused`** (`Manager.pause`), and goes the way of one that was stopped for the budget: it costs its disk, starts when there is room, and is destroyed once it is idle, with its unsaved work copied. `cloud.paused` is not sent, since its text says that the budget is used up. The reason is in the detail of the node and in the log.
- **The pool keeps the last failure of each machine type of an account** (`dropFailedBefore`). One with a name stays, as the acceptance of a release reads the failure of its own node. So does one that was ready before, which somebody may miss.
- **A stop for the budget is told once it is saved.** `cloud.paused` was sent each minute while the record could not be written, and also for a node that somebody was destroying.

## Alternatives considered

- **Have `Start` fail when there is no machine**: it is where the wrong answer comes from. Each adapter would need it, and a node that waits for the budget for days would still count its disk. One look at the list covers both.
- **Destroy a pool node that is off**: cheapest. Its disk can hold work that exists nowhere else.
- **Start a node again that the user approved**: whoever pays for that machine may have stopped it on purpose. The pool's are the daemon's own.
- **Let failed nodes expire after a day**: it needs the time of the failure in the record, and a night with three accounts still leaves hundreds.

## Consequences

- Stopping a machine of the pool at the provider does not keep it off. `kaji cloud destroy` does what was meant.
- A machine that Azure calls "stopped", shut down from inside, costs as much as a running one and does not count as off (`azureCloud.power`). Such a node still stays `ready`.
- A node whose machine runs but whose daemon never answers again is kept, as [the daemon owns cloud nodes](../feature/2026-12-26-daemon-owns-cloud-nodes.md) decided: it may be working.
- The reasons of earlier failures are in the log and in `cloud.step_failed` only.

## Verification

`TestStoppedNodeWhoseMachineWasDeleted`, `TestPoolNodeThatWasShutDownStartsAgain`, `TestStopThatIsNotSavedIsNoEvent` and `TestPoolKeepsOneFailureOfEachKind` in `packages/daemon/fleet/cloud/pool_test.go` fail without the change. No run has used a real cloud account.
