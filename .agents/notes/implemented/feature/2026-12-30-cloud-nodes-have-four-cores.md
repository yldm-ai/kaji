# Agent Note: Cloud nodes have four cores

Status: implemented

## Problem

The default node had two cores at Google Cloud and Azure, and at least two sessions were placed on it. On 2026-12-30 linking the test program of `packages/daemon/server` on a node with two cores and 4 GB (`Standard_B2als_v2`) took 14.5 minutes, of which 3.5 were CPU time: the rest was waiting for memory and the disk. A second session on such a node makes both slower.

## Decision

- **Every provider's default type has at least four cores**: `e2-standard-4`, `Standard_D4s_v5`, `c7i.2xlarge` as before, `ecs.g7.xlarge`, `S5.LARGE16`, `ecs.g3i.xlarge`.
- **A machine with two cores or fewer runs one placed session** (`protocol.SmallHostCores`), unless `placement.max_sessions` is set. This holds for every host and not only for cloud nodes: a build is no faster on a small computer at home, and existing nodes follow with their update.
- **Placement uses small hosts last** (`placement.Compare`), before it looks at the load. An idle small host otherwise always wins against a larger one that works.
- **The pool turns to small types last.** `CloudTypeCores` reads the cores from the name of the type. Without an approved default type the pool takes the cheapest with four cores; among small ones only, the most expensive, since the cheapest have 2 GB of memory. A small node counts as room for one piece of waiting work.

The prices are compared in [the documentation](../../../../docs/cloud-nodes.md#machine-size). A node costs almost twice as much per hour, and a session on it about a tenth less, as disk and address are shared by two.

## Alternatives considered

- **Refuse small types in the pool**: it would break configurations that name one on purpose.
- **Recognize light work and send only that to small hosts**: nothing in a request says how heavy it will be. `placement.TaskTier` names light, standard and heavy work, but nothing sets it for a placement yet, and it is meant to advise only. Once it does, small hosts can take light work first. Until then taints and tolerations do it for those who know.
- **Give small pool nodes a taint**: work without the toleration would wait, and the pool would make one more node for it that it may not use.
- **`Standard_D4as_v5` as the default at Azure**: a tenth cheaper. Core quotas are per family, and subscriptions set up for the default so far have theirs for Dsv5.
- **`c7i.xlarge` at AWS**: half the price, but 8 GB for two sessions that build. It stays approved.

## Consequences

- The daily budget of 30 USD lasts for 6 nodes at Google Cloud around the clock instead of 11, and core quotas are used up twice as fast.
- A configuration that names a small type keeps it. The nodes it makes run one session each, so more of them are made for the same work.
- A small computer that ran two placed sessions runs one after its update.

## Verification

`TestCloudTypeCores`, `TestPoolPrefersFourCores`, `TestSmallTypesComeLast`, `TestSmallNodesTakeOnePieceOfWork`, `TestCapsDefaultToTheMachine` and `TestCompareBreaksTies`. No cloud account was used, and no build was timed on a node with four cores.
