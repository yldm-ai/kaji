# How placement and autoscaling decide

What the daemon does when work is to run on any host, for people who change that code or wonder about a decision. How to use it is in [Several computers](fleet.md#automatic-placement) and [Cloud nodes](cloud-nodes.md).

The daemon decides by rules and from numbers it has already. No agent session, prompt or model takes part, so the same readings give the same host. Why is in [the decision note](../.agents/notes/implemented/architecture/2026-12-30-no-model-decides-where-work-runs.md).

## From the request to a host

1. The latest reading of every host is taken: CPU, load, memory, disk, running sessions, reservations and queued work. The control computer keeps them up to date (`placement.Placer`).
2. Each host has worked out its free slots from what is free now below its limits, less what is reserved and what just started (`PlacementConfig.Effective`, `placement.Gauge`).
3. Hosts that cannot take the work are left out, each with a reason: offline, no recent answer, an outdated daemon, a label it lacks, a taint the work does not tolerate, its role, a cordon, a limit it is over, or no free slot.
4. The work gets a tier, light, standard or heavy, by fixed rules (`placement.RuleTier`): what the request says, then `cloud.tier` in `kaji.yaml`, then certain words of the prompt, otherwise standard.
5. The rest is put in order (`placement.Compare`): a host with room first, then one with more than 2 cores before a smaller one, then the lower load in whole percent, then more free slots, then fewer sessions. Hosts that are equal in all of that take turns, beginning after the one that took work last. Those whose cores suit the tier then go first (`placement.OrderFor`): light work leaves the large hosts free, and a host that is too small comes last. It gets the work only when the pool cannot make a larger node.
6. The first host is asked to reserve room. It checks there what only it knows, such as the project, its tools and its agents, and may refuse. Then the next one is asked.
7. When no host takes it, the work is stored in a queue that survives a restart of the daemon, and the cloud pool is asked for a node of that tier.

## Growing the pool

- The pool creates one node at a time, in the order of `cloud_pool.prefer`: Google Cloud, Azure, AWS unless you change it, and for light work Azure first. An account without budget, credentials or a machine is passed over.
- Every provider names the zones to go on with. When a zone has no machine, what was made there is removed and the next zone is tried.
- Creating a node goes on beside the decision, and work waits in the queue meanwhile. A node takes work once it is ready, has joined and answers.

## Seeing why

`kaji cluster load` prints for each host its readings and why it takes no work, which host is next and why, and the last decision with the hosts that were passed over. The app, the status page and the daemon's log have the same words, which the daemon writes.

## What is not used yet

`packages/daemon/fleet/placement` also has a classifier of tasks (`JevClient`): it asks a model for the tier of a task. **Nothing calls it**: the tier comes from the rules above, and there is no cache for answers of a model. Whoever connects it has to keep to these rules:

- Its answer only refines what a task is expected to need. It never overrides limits, reservations, labels, taints, cordons, budgets or the order of the providers.
- Placement never waits for it. Without an answer at hand, the rules decide at once.
- An unknown tier, a confidence below 0.75 or an answer after 2 seconds does not count (`AcceptJevDecision`).
- Prompts and credentials go into no log and no decision.
