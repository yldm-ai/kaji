# Agent Note: Work has a tier, and nodes are made for it

Status: implemented

## Problem

One default machine fits no work well. A spelling fix on four cores costs almost twice of what it needs, and a full build on four cores holds up the second session there. The owner asked for three sizes, chosen by the work, with the cost of a session in view.

## Decision

- **`protocol.TaskTier` is light, standard or heavy**, for 2, 4 and 8 cores. It is on a placement request, a reservation and the spec of a cloud node. The machines and prices are in [the documentation](../../../../docs/cloud-nodes.md#machine-size).
- **Rules choose it first, with bounded Jev refinement for ambiguous prompts** (`placement.RuleTier`, `placement.TierClassifier`): the request, then `cloud.tier` in `kaji.yaml`, then fixed prompt rules; only when those are ambiguous does `TierClassifier` consult Jev with a 2-second hard timeout, 0.75 confidence gate, TTL cache, and rule fallback ([Jev classifies ambiguous work tiers](2026-12-30-jev-classifies-ambiguous-work-tiers.md)). A word about building or testing keeps work from being light, since a build on a small node hurts more than a text on a large one.
- **Too small a host is a last resort.** While the pool can make a node that suits the work, the work waits for it (`cloud.Want.Suits`). When it cannot, for whatever reason, the smaller host takes the work at once. The wait has the limit of any wait for a node, counted from when the work was asked for, so that nodes that others take do not prolong it.
- **Tiers wait for nodes of their own.** Waiting work and nodes on their way are counted by tier. A light node must not count as room for a build, nor the reverse.
- **`cloud_pool.prefer` holds for all tiers.** Light work went to Azure first, where two cores cost half of what they do elsewhere, until [the credit at AWS and Google Cloud came first](2027-01-01-the-pool-uses-the-budget-that-was-approved.md).
- **A light or heavy type that cannot be had holds back only that type**, not the account, whatever the reason: its price, the budget, a quota for cores, or a quote that fails. A heavy node over the cap does not keep standard work waiting, and the heavy work gets a standard node. When the standard type cannot be made either, the account waits. What fails on a machine that runs, such as the installation of Kaji, holds back the account as before.
- **The disk follows the machine and not the tier**: a standard node that stands in for a heavy one would otherwise go over the cap for its disk.
- **The cost of a session** is the node with its disk and address, divided by the sessions it is made for. It is in the pool status, quotes and nodes.

`instance_type` stays the type for standard work, so existing configurations keep their meaning. `cloud_pool.tiers` names others.

## Alternatives considered

- **Ask the Jev classifier**: it would send prompts out and put a model on the path of placement, which [the design](../../../../docs/placement-autoscaling.md) rules out. It stays without callers.
- **Treat "run all tests" as heavy**: agents are told that in most prompts, and most suites run well on four cores.
- **Let light work share free room on standard nodes that are on their way**: one count for all tiers is simpler, but work then waits for nodes that do not suit it.
- **Fail heavy work without a large machine**: fleets without a pool would lose work that they do today.
- **A cap of two sessions on hosts with 8 cores**: other hosts of that size run more light sessions well. The free slots follow the measured load.

## Consequences

- With a pool, standard work that used to start at once on a small host now waits some minutes for a node.
- A list in `cloud_pool.types` without the new types keeps the old behavior: light work gets the standard node.
- A host with 3 or 4 cores runs at most three placed sessions instead of four.
- AWS nodes are half as large as before for standard work, with the same memory.
- An older control computer ignores the tier. The CLI refuses `--tier` at a daemon without the feature `taskTiers`.

## Verification

`TestRuleTier`, `TestOrderForATier`, `TestTierNodes`, `TestTiersOfThePool`, `TestGrowGoesByTheTier`, `TestTiersWaitForNodesOfTheirOwn`, `TestTierFallsBack`, `TestTierTypeThatCannotBeHadHoldsOnlyItself`, `TestQuoteTellsTheCostOfASession`, `TestTaskTierOfARequest`, `TestHeavyWorkWaitsForALargeNode` and `TestWhyPlacedGoesByTheTier`. All use fake providers; no machine was created in a real account.
