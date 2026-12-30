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

## Implemented in this PR

Exact-load ties now rotate after the host whose reservation was most recently observed. This leaves materially less-loaded hosts first, preserves source order before any placement, and prevents a source-first host from becoming a pile-up point when hosts are equally idle.

## Verification

`gofmt` completed successfully. The focused Go test command could not start because the module cache lacks the private `github.com/nsgo-dev/nsgo-voice` revision and network access to that repository requires credentials. No test failure in the changed code was observed; the blocker is dependency resolution before compilation.
