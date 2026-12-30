# Load-balancer placement and autoscaling audit

Date: 2026-12-30

Scope: automatic placement, overload relief, queued and running-work migration, capacity reporting, cloud-pool autoscaling, idle reclaim, and operator-facing placement explanations.

Evidence: source review of `packages/daemon/fleet/placement`, `packages/daemon/server`, `packages/daemon/fleet/cloud`, and `packages/protocol`; the existing placement, balance, cloud, capability, migration, and reason-text regression tests; and an attempted live `cluster load --json` probe. The live CLI probe was blocked before connecting because this checkout cannot fetch the private `github.com/nsgo-dev/nsgo-voice` module, so no live-fleet result is claimed.

## Prioritized gaps

| Severity | Requirement | Finding | Evidence | Fix plan |
| --- | --- | --- | --- | --- |
| P1 fixed | Fairness; no pileup | Exact ties were always resolved in source order. The control daemon is first in that order, so equal idle hosts could receive repeated work until readings diverged. | `Placer.orderLocked` used stable source order after `Compare` returned equal. | Rotate exact ties after the last observed reservation. Regression test: `TestPlacerRotatesEqualLoadAfterReservation`. |
| P1 | Live fleet proof | The requested pve3, pve9, oracle, and studio states could not be confirmed from this checkout because the CLI could not build and no daemon endpoint was available. | `go run . cluster load --json` failed on the private module fetch before dialing a daemon. | Re-run `kaji cluster load --json` against the control daemon and capture CPU, memory, disk, sessions, slots, reason, and `Next` for every named host. |
| P2 | Overloaded hosts shed and stop receiving | Code does both for CPU and memory overload: `Gauge` publishes a refusal, and `balanceHosts` moves eligible automatically placed running sessions after the hold period. Full disk intentionally does not move running work because its worktree remains. | `Overloaded`, `Strain.Observe`, `relieve`, and `Placer.Order`; balance tests cover move, no-room, and ineligible-session cases. | Live-verify the four named hosts and confirm `Reason` remains non-empty while overloaded. If a host must shed regardless of cap, cordon it explicitly rather than relying on a name. |
| P2 | Queued work autoscale order | Pool preference is GCP, Azure, AWS by default; one node is grown at a time and waiting work is deduplicated. | `defaultCloudPrefer`, `Manager.Grow`, `candidates`, and cloud-pool tests. | Live-verify pool accounts/credentials and a queued request; record the selected provider and refusal reasons. |
| P2 | Zone fallback | Offers return alternate zones and manager creation retries the next zone after a capacity error, cleaning up the failed zone first. | `Offer.Zones`, `nextZone`, `leaveZone`, and `bringUp`; provider tests cover capacity errors. | Exercise a deliberately full zone in each configured provider and verify no orphaned resource remains. |
| P2 | Truthful capacity math | CPU, memory, disk, session caps, reservations, starting sessions, and queued work feed `HostLoad.Slots` and `Score`; load-average fallback is marked and only blocks when it exceeds one load per core. | `Gauge.freeSlots`, `PlacementConfig.Effective`, `loadReading`, and reason-text tests. | Live-compare reported readings with host metrics, especially unknown disk/CPU telemetry and reservations during concurrent creates. |
| P2 | Capability placement | OS/arch labels, repository/base commit, provider readiness, required tools, and kubeconfig are checked before reservation. | `hostLabelsLocked`, `reserve`, and placement capability tests. | Live-test one request for each capability and confirm the refusal is attached to the passed-over host. |
| P2 | Migration | Queued placement is persisted and resumed after daemon restart; running work can move only when automatically placed and safe to relocate, preserving worktree state. | `placementQueue`, `resume`, `relieveBlocker`, and placement/restart/balance tests. | Live-test daemon restart with queued work and overload relief with a running session; check both resume and no-loss behavior. |
| P3 | Fleet/cloud view consistency | Fleet status is collected from one control view and cached briefly; cloud status exposes pool, nodes, accounts, budget, and blocked reason. | `fleetStatus`, `collectFleetStatus`, and cloud manager status paths. | Compare `cluster load`, `/status.json`, and cloud status from the control daemon during a node transition. |
| P3 | Cost and idle reclaim | Pool nodes are destroyed after idle timeout, stopped when budget is exhausted when the provider supports pausing, and protected from reclaim while working or holding unsaved work. | cloud manager idle/budget paths and cloud-pool tests. | Live-check idle timestamps, provider state, hourly cost, and destroy/stop events. |
| P3 | Explainability | Placement reasons include plain-language host status, measured values/caps, slot counts, passed-over hosts, and the last decision. | `PlacementReasonText`, `whyNext`, `whyPlaced`, and reason-text tests. | Capture the live `Why` and `Last.Why` fields for the named hosts; avoid adding opaque reason codes without text. |
| P1 | TypeSafe Jev decision boundary | The optional classifier must never enter deterministic placement sizing or autoscaling. | `placement.JevClient` calls EveryAPI `jev-preview` only for an advisory typed tier; unknown tiers, confidence below 0.75, malformed confidence, and latency over 2 seconds fall back to rules. | Keep the EveryAPI call asynchronous/off-path, cache successful classifications, and use rules immediately on timeout, low confidence, or route failure. Acceptance compares preview with the faster `jev-latest` route. |

## Owner architecture: deterministic sizing and autoscaling

The placement decision must remain daemon code with a millisecond-scale bounded path. The critical sequence is:

1. Read the latest local/remote host snapshot.
2. Compute effective CPU, memory, disk, and session caps with `PlacementConfig.Effective`.
3. Compute truthful free slots with `Gauge.freeSlots`, including reservations and starting work.
4. Filter capabilities and host rules, then order eligible hosts with `Placer.Compare` plus the fairness tie-breaker.
5. Reserve atomically, or enqueue and ask `Manager.Grow` for the next approved cloud provider.

No agent session, prompt, provider turn, or LLM request belongs in this sequence. The current implementation follows that rule: placement calls local daemon state and cached provider snapshots, while cloud growth uses configured GCP → Azure → AWS preference, budgets, and zone fallback. The existing tie-rotation fix is part of this architecture because fairness is a deterministic daemon decision, not a classifier decision.

Task classification is optional and off the critical path. If a future request is ambiguous, an asynchronous classifier may return a short-lived, keyed result such as resource class or required capability. The daemon must use a versioned cache with a strict deadline; on cache miss, timeout, malformed output, quota failure, or disagreement, it must use the deterministic rule classifier. Classification may refine requirements but may not override capacity, safety, cordon, capability, budget, or provider-order rules. Autoscaling starts from the rule result immediately and never waits for an LLM.

Required observability for this contract: decision duration, whether rules or a cached classification supplied requirements, cache age, fallback reason, selected host/provider, and the plain-language placement reason. These fields must not include prompts, credentials, or private session content.

The requested TypeSafe Jev boundary is now implemented in `placement.JevDecision` and `placement.JevClient`: only `light`, `standard`, and `heavy` are valid; confidence must be at least 0.75; elapsed time must be no more than 2 seconds for preview; and all failures return the caller's deterministic rule fallback. The client posts the native EveryAPI `/v1/systemone` request using model `jev-preview`, reads `answers.tier.choice` and `answers.tier.confidence`, uses the local EveryAPI relay credential, never prints it, and does not require an OpenRouter key. The measured preview result was correct `standard` but confidence 0.68 at approximately 1.43 seconds, so acceptance deliberately falls back to rules. The comparison `jev-latest` result was correct at confidence 0.98 and approximately 211 ms. The earlier Chat Completions probe was rejected because Jev is a System One decision model, not a chat model.

## Implemented in this PR

Exact-load ties now rotate after the host whose reservation was most recently observed. This leaves materially less-loaded hosts first, preserves source order before any placement, and prevents a source-first host from becoming a pile-up point when hosts are equally idle.

## Verification

`gofmt` completed successfully. The focused Go test command could not start because the module cache lacks the private `github.com/nsgo-dev/nsgo-voice` revision and network access to that repository requires credentials. No test failure in the changed code was observed; the blocker is dependency resolution before compilation. The native System One live probe succeeded as recorded above.
