# Agent Note: No pool node costs money unseen

Status: implemented

## Problem

An audit of how the pool takes machines back found four ways past the rules, all in `packages/daemon/fleet/cloud`:

- A node that did not answer stayed `ready` for good. Only its detail said so. Its tasks were given up after an hour (`taskLostAfter` in `packages/daemon/server`), so the machine went on costing money for nothing, until the budget of the day was used up. At 0.195 USD per hour for one standard node, that is never.
- A machine that was shut down in another way, such as by a program on it, looked the same. It was counted at its full price and nothing started it.
- At the daily cap an idle node is destroyed. When that was refused, `hold` ended without stopping it or saying so, and the node ran on past the cap.
- A node of the pool that did not come up stayed in the list until somebody dismissed it. While a provider has no machines, each account adds one every 10 minutes.

## Decision

- **Only an answer of the provider counts** (`Manager.silent`). Every 5 minutes it is asked about a node that says nothing. While it does not answer either, this computer may be offline, and nothing happens.
- **The third time is an event**, `cloud.step_failed` with the step "reach the node" and the cost, once. This holds for nodes that a user approved too.
- **The eighth time a node of the pool is stopped and started again**, after 36 to 48 minutes. That is before its tasks are given up, so that they can go on. It takes the way of a node over the budget: `paused`, room in the budget, start, and everything `bringUp` does, which installs Kaji again. Unsaved work stays on the disk, and the usual idle rule copies it afterwards.
- **A node that does not come up again rests stopped** (`restUp`), 5 minutes at first and up to an hour. It was tried every 5 minutes with the machine running.
- **A machine of the pool that the provider calls stopped is `paused` at once** and goes on by the same way.
- **At the cap, a node that cannot be destroyed is stopped.** When the provider refuses to stop it three times in a row, that is an event.
- **A failed node of the pool that was never ready is forgotten after a day** (`failedKept`). One that had been ready stays, since work may be lost with it, and so does one that a user approved.

## Alternatives considered

- **Destroy a silent node**: cheapest. It may hold work that exists nowhere else, and nobody can ask it.
- **Only tell about it**: nothing is cut off. At night nobody reads it, and the tasks are given up after an hour all the same.
- **Restart only Kaji, over SSH**: sessions in other processes would live on. systemd starts a daemon that ended already, so what is left is mostly a machine without memory, disk or network, where SSH does not answer either.
- **Start it again after an hour or more**: a broken connection has more time to heal. The tasks are failed by then and done elsewhere, so the node would come back with work twice.
- **Count the time instead of the answers**: simpler. A computer that wakes from sleep would stop its nodes before the first connection is back.
- **Leave a machine stopped that was stopped outside Kaji**: somebody may have done it on purpose at the provider. Its work would wait forever, and an idle node is destroyed half an hour after it started.

## Consequences

- When SSH is blocked and the provider can be reached, as in some networks, nodes of the pool that work are stopped after about 40 minutes, and what runs there is cut off. Before, its tasks were given up 20 minutes later.
- An EveryAPI token is made again after each start, as after a stop for the budget.
- While the daemon is off, still nothing watches the nodes.

## Verification

`silent_test.go` in `packages/daemon/fleet/cloud` covers each point with a fake clock. Two real daemons, with a provider whose machine is the second daemon's process, went through the same on a Linux computer. No real cloud account was used.

Related: [the pool works within a budget](../feature/2026-12-26-the-cloud-pool-works-within-a-budget.md) owns the cap and the stop, [the daemon owns cloud nodes](../feature/2026-12-26-daemon-owns-cloud-nodes.md) the life of a node.
