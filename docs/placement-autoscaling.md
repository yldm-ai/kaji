# How placement and autoscaling decide

What the daemon does when work is to run on any host, for people who change that code or wonder about a decision. How to use it is in [Several computers](fleet.md#automatic-placement) and [Cloud nodes](cloud-nodes.md).

The daemon chooses the host by rules and from numbers it has already. No agent session or model takes part in that, so the same readings give the same host. Only how heavy the work is may come from [a model](#advisory-task-classifier-jev), when the rules cannot tell. Why is in [the decision note](../.agents/notes/implemented/architecture/2026-12-30-no-model-decides-where-work-runs.md).

## From the request to a host

1. The latest reading of every host is taken: CPU, load, memory, disk, running sessions, reservations and queued work. The control computer keeps them up to date (`placement.Placer`).
2. Each host has worked out its free slots from what is free now below its limits, less what is reserved and what just started (`PlacementConfig.Effective`, `placement.Gauge`).
3. Hosts that cannot take the work are left out, each with a reason: offline, no recent answer, an outdated daemon, a label it lacks, a taint the work does not tolerate, its role, a cordon, a limit it is over, or no free slot.
4. The work gets a tier, light, standard or heavy: deterministic rules run first (`placement.RuleTier`: explicit `--tier`, then `cloud.tier` in `kaji.yaml`, then fixed heavy/light rules, and empty prompts default to standard). Only when rules are ambiguous does `placement.TierClassifier` check its bounded TTL cache and ask EveryAPI Jev (`jev-latest` via `POST /v1/systemone`) under a hard 2-second timeout and 0.75 confidence gate, falling back immediately to `standard` on any failure.
5. The rest is put in order (`placement.Compare`): a host with room first, then one with more than 2 cores before a smaller one, then the lower load in whole percent, then more free slots, then fewer sessions. Hosts that are equal in all of that take turns, beginning after the one that took work last. Those whose cores suit the tier then go first (`placement.OrderFor`): light work leaves the large hosts free, and a host that is too small comes last. It gets the work only when the pool cannot make a larger node. With `cloud_pool.overflow_only` the cloud nodes come after all other hosts that are large enough, and a host with `placement.builds_elsewhere` is large enough for any tier ([why](build-in-the-cloud.md)).
6. The first host is asked to reserve room. It checks there what only it knows, such as the project, its tools and its agents, and may refuse. Then the next one is asked.
7. When no host takes it, the work is stored in a queue that survives a restart of the daemon, and the cloud pool is asked for a node of that tier.

## Growing the pool

- The pool creates one node at a time, in the order of `cloud_pool.prefer`: AWS, Google Cloud, Azure unless you change it. It is asked as soon as no host takes the work, and goes on until the nodes on their way have room for everything that waits. An account without budget, credentials or a machine is passed over.
- Every provider names the zones to go on with. When a zone has no machine, what was made there is removed and the next zone is tried.
- Creating a node goes on beside the decision, and work waits in the queue meanwhile. A node takes work once it is ready, has joined and answers.

## Seeing why

`kaji cluster load` prints for each host its readings and why it takes no work, which host is next and why, and the last decision with the hosts that were passed over and the tier classification reason (showing `source jev` or `source rules` with tier, confidence, latency, cache hit or fallback reason). `kaji cluster load --json` also exposes structured `last.tier` and aggregate `tierStats`. The app, the status page and the daemon's log have the same words, which the daemon writes.

## Advisory task classifier (Jev)

`packages/daemon/fleet/placement` connects `JevClient` through `TierClassifier` strictly for ambiguous tier classification:

- Deterministic rules always run first; explicit request tiers, `kaji.yaml` tiers, matched keyword rules, and empty prompts never call Jev.
- Jev gets the first 2000 bytes of the prompt, with its line breaks and repeated spaces taken out, and nothing else about the work. It is asked with the key of the EveryAPI sign-in on the daemon's computer; without one, no prompt leaves it.
- Accepted Jev decisions are cached in memory (bounded LRU with TTL, keyed by SHA-256 of model and normalized task text) and deduplicated across concurrent requests with `singleflight`.
- Its answer only refines the advisory task tier (`light`, `standard`, or `heavy`). It never decides or overrides host choice, limits, caps, reservations, labels, taints, cordons, cloud budgets, provider order, or spending.
- An unknown tier, a confidence below 0.75, an answer after 2 seconds (`AcceptJevDecision`), missing credentials, or any network/HTTP error falls back immediately to deterministic rules.
- Prompts and credentials never enter placement reasons, errors, logs, cache keys, or telemetry.

To try it with the real Jev, run `KAJI_LIVE_JEV=1 EVERYAPI_CREDENTIALS=~/.config/everyapi/credentials.json go test ./packages/daemon/server -run TestLiveJevPlacement -v`. It sends five made-up prompts and creates no cloud machine.
