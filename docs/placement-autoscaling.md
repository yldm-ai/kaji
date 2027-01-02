# How placement and autoscaling decide

What the daemon does when work is to run on any host (`--on auto`), for people who change that code or wonder about a decision. How to use it is in [Several computers](fleet.md#automatic-placement) and [Cloud nodes](cloud-nodes.md).

Automatic placement (`--on auto`) defaults to **TypeSafe Jev** (`jev-latest` via EveryAPI `POST /v1/systemone`, using the local EveryAPI `relay_key`), combining task locality constraints, live host CPU/memory/free slots, and compute tier in one bounded decision, with immediate logged fallback to deterministic daemon rules whenever Jev is unavailable or low-confidence. Hard locality guardrails, host caps, cordons, reservations, and cloud budgets remain deterministic rules in the daemon. Why is in [TypeSafe Jev decides automatic placement by default](../.agents/notes/implemented/architecture/2027-01-02-jev-decides-auto-placement.md) and [No model decides where work runs](../.agents/notes/implemented/architecture/2026-12-30-no-model-decides-where-work-runs.md).

## From the request to a host

1. The latest reading of every host is taken: CPU, load, memory, disk, running sessions, reservations and queued work. The control computer keeps them up to date (`placement.Placer`).
2. Each host has worked out its free slots from what is free now below its limits, less what is reserved and what just started (`PlacementConfig.Effective`, `placement.Gauge`).
3. Hosts that cannot take the work are left out, each with a reason: offline, no recent answer, an outdated daemon, a label it lacks, a taint the work does not tolerate, its role, a cordon, a limit it is over, or no free slot.
4. For movable `--on auto` work on the control computer, `placement.TierClassifier.DecidePlacement` calls TypeSafe Jev (`jev-latest` via EveryAPI `POST /v1/systemone`) under a hard 2-second timeout and 0.75 confidence gate with:
   - **Task locality constraints** (`none`, `bw_credentials`, `local_files`, `windows`, `ios_simulator`, `gitea_intranet`).
   - **Eligible hosts with live metrics**: real-time CPU% vs cap, memory% vs cap, free slots, running/reserved/queued sessions vs max sessions, core count, OS/arch, cloud/overflow/control/asking-host role, and custom labels.
   - **Compute tier**: explicit `--tier` and `kaji.yaml` `cloud.tier` take precedence; otherwise Jev refines ambiguous tiers (`light`, `standard`, `heavy`).
5. **Hard locality guardrails**: any accepted non-`none` constraint (`bw_credentials`, `local_files`, `windows`, `ios_simulator`, `gitea_intranet`) immediately filters out all cloud nodes (`HostMatchesConstraint`), pins OS/host-specific work to matching physical hosts (Windows -> `os=windows`, iOS Simulator -> `os=darwin`, local files -> requesting local host), and forbids spinning up new cloud nodes (`AllowsCloudGrow() == false`).
6. **Host ordering & rules fallback**: when Jev accepts a host decision (and respects `cloud_pool.overflow_only`), Jev's chosen host is tried first, followed by compatible hosts ordered by Jev probability. Whenever Jev falls back (missing EveryAPI credentials, timeout, HTTP error, invalid response/host/constraint, or confidence below 0.75), placement immediately falls back to deterministic rules (`placement.Compare`, which adds to the CPU what sessions that just went to a host are expected to take, + `placement.OrderFor`), logs `"placement fell back to rules"` at `Warn`, and records the exact fallback reason in `PlacedBecause`, `daemon.log`, and `PlacementStatus`. Work that waits keeps the constraint that was accepted once, also when Jev fails or answers otherwise later. It asks again only when other hosts could take it, or after 30 seconds, and not at all while the constraint leaves at most one host.
7. **Work that comes at the same moment** sees each other: from the moment it reads the order until its host has answered, each piece of work counts there like a reservation (`placement.Claim`). When other work took room on the chosen host while Jev was asked, or the work waited since, the least loaded host of the same kind goes first instead (`Claim.Settle`, [why](../.agents/notes/implemented/bug-fix/2027-01-02-work-that-comes-at-once-spreads.md)).
8. The first host is asked to reserve room. It checks there what only it knows, such as the project, its tools and its agents, and may refuse. Then the next one is asked.
9. When no host takes it, the work is stored in a queue that survives a restart of the daemon. A paused host with a command in `wake_hosts` that meets the locality constraint [is woken](fleet.md#hosts-that-pause-while-they-are-idle). Without one, and unless the constraint forbids cloud, the cloud pool is asked for a node of that tier. Heavy work asks the pool first.

## Growing the pool

- The pool creates one node at a time, in the order of `cloud_pool.prefer`: AWS, Google Cloud, Azure unless you change it. It is asked as soon as no host takes the work (and the task has no locality constraint forbidding cloud), and goes on until the nodes on their way have room for everything that waits. An account without budget, credentials or a machine is passed over.
- Every provider names the zones to go on with. When a zone has no machine, what was made there is removed and the next zone is tried.
- Creating a node goes on beside the decision, and work waits in the queue meanwhile. A node takes work once it is ready, has joined and answers.

## Seeing why

`kaji cluster load` prints for each host its readings and why it takes no work, which host is next and why, and the last decision with the hosts that were passed over, the Jev placement reason (`placement by jev (...)` or `placement by rules (fallback ...)`), and the tier classification reason. `kaji cluster load --json` exposes structured `last.jev`, `jevStats`, `last.tier`, and `tierStats`. The daemon's log (`daemon.log`) records structured `"placement decision"`, `"placement fell back to rules"`, and `"placed new work"` events with model, chosen host, constraint, confidence, latency, fallback reason, and plain explanation.

## TypeSafe Jev placement boundaries

`packages/daemon/fleet/placement` connects `JevClient` through `TierClassifier`:

- Default model is always `jev-latest` via EveryAPI `POST https://api.everyapi.ai/v1/systemone` using the local EveryAPI `relay_key` (`EVERYAPI_CREDENTIALS`, `$XDG_CONFIG_HOME/everyapi/credentials.json`, or `$HOME/.config/everyapi/credentials.json`). Never uses `jev-preview` by default and never requires an OpenRouter key.
- Jev gets the first 2000 bytes of the prompt (line breaks and repeated spaces collapsed) alongside sanitized host capability and live CPU/memory/slot metrics. Without an EveryAPI credential, no prompt leaves the host and placement falls back immediately to rules with `fallback no_credential`.
- Jev never overrides host caps, cordons, reservations, labels, taints, `cloud_pool.overflow_only`, cloud budgets, provider order, or spending, and hard locality guardrails prevent any constrained task from touching cloud nodes.
- Prompts and credentials never enter placement reasons, errors, logs, cache keys, or telemetry.

To try it with the real Jev, run `KAJI_LIVE_JEV=1 EVERYAPI_CREDENTIALS=~/.config/everyapi/credentials.json go test ./packages/daemon/server -run TestLiveJevPlacement -v`. It verifies queued pool growth, heavy-node sizing, and 3-task constraint routing (pure code -> cloud, `bw` credentials -> `mac-studio`, Windows -> `pc-win11`) against real `jev-latest` without creating billable cloud VMs.
