# Agent Note: A stopped node without a machine ends

Status: implemented

## Problem

A pool node over the budget is `paused`: its machine is stopped and keeps its disk. When somebody deleted that machine at the provider meanwhile, nothing noticed. Only a ready node was compared with the provider's list, and the adapters of AWS, Google Cloud and Azure start a machine that does not exist without an error. So the node became `booting`, counted with its full price, failed, and began again every 5 minutes. The daily budget and `hourly_cap_usd` paid for a machine that was not there, which can keep the pool from making one that is.

## Decision

- **A stopped node is looked for at the provider** before it is started, and every 5 minutes while it waits for the budget (`Manager.waitForBudget`). When the machine is not listed twice in a row, the node ends with the same failure as a ready one. Its disk went with the machine, so nothing is lost by that.
- **Nothing is started after the first time.** The list can lack a machine for a moment, and a node that starts counts with its full price.
- **A start without a machine is a failed start** (`Manager.startMachine`), also after a restart of the daemon in the middle of one. The node is `paused` again and goes the same way.

## Alternatives considered

- **Have `Start` of each adapter fail when there is no machine**: it is where the wrong answer comes from. A node that waits for the budget for the rest of the day would still count its disk, and the next adapter could forget it.
- **End the node at the first look**: simpler. An error is never taken for "gone", but a list that is a moment behind would be, and the record is all that leads to the machine.

## Consequences

- A stopped node costs one more request to the provider every 5 minutes.
- A machine that is deleted in the minutes in which it starts is noticed once that start failed and the node rests stopped (`Manager.restUp`).

## Verification

`TestStoppedNodeWhoseMachineWasDeleted`, `TestDeletedMachineIsNotStartedAfterACrash` and `TestMachineDeletedWhileItStartsEnds` in `packages/daemon/fleet/cloud/pool_test.go` fail without the change. A real daemon went through both on a Linux computer, with the EC2 API played by a local server. No real cloud account was used.

Related: [no pool node costs money unseen](2027-01-01-no-pool-node-costs-money-unseen.md) owns the rest of a node that does not come up, [the pool works within a budget](../feature/2026-12-26-the-cloud-pool-works-within-a-budget.md) owns the stop, [the daemon owns cloud nodes](../feature/2026-12-26-daemon-owns-cloud-nodes.md) the life of a node.
