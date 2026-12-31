# Agent Note: Jev classifies ambiguous work tiers

Status: implemented

## Problem

Live placement called `placement.RuleTier` and `placement.OrderFor`, leaving `placement.JevClient` unused outside its unit tests. Tasks whose prompts did not match explicit `--tier`, `kaji.yaml` `cloud.tier`, or the fixed keyword regexes always defaulted to `standard`, even when the work was clearly light or heavy. Operators also lacked structured telemetry and plain placement reasons distinguishing rule-based tier choices from Jev-advised ones.

## Decision

- **Deterministic rules run first; Jev runs only for ambiguous prompts** (`placement.TierClassifier` in `packages/daemon/fleet/placement/classifier.go`). Explicit request tiers (`--tier`), repository tiers (`cloud.tier` in `kaji.yaml`), deterministic heavy/light keyword rules, and empty prompts resolve directly with `source rules` and make zero outbound calls.
- **Bounded, cached, singleflight Jev path.** Ambiguous prompts check an in-memory TTL LRU cache (`github.com/hashicorp/golang-lru/v2/expirable`, 1024 entries, 30-minute TTL) keyed by the SHA-256 hash of `(model, normalizedPrompt)` so raw prompts are never retained in cache keys. Cache misses deduplicate concurrent identical prompts via `singleflight` and call EveryAPI `POST /v1/systemone` with `jev-latest` under a hard 2-second timeout (`JevDecisionTimeout`) and 0.75 minimum confidence gate (`AcceptJevDecision`).
- **Immediate rule fallback on any failure.** Missing EveryAPI credentials, timeouts, cancellations, HTTP errors, malformed JSON, unknown tiers, and low-confidence answers fall back immediately to the deterministic rule tier (`standard`) without blocking placement. Failures are not cached in the positive LRU.
- **Strict non-override boundary.** Jev only outputs an advisory `TaskTier` (`light`, `standard`, or `heavy`). Host selection, CPU/memory/disk/session caps, reservations, labels, taints, cordons, cloud budgets, provider order, and spending remain deterministic daemon rules ([No model decides where work runs](../architecture/2026-12-30-no-model-decides-where-work-runs.md), [Work has a tier](2026-12-30-work-has-a-tier.md)).
- **Secret-free telemetry and plain placement reasons.** Every movable placement records `protocol.PlacementTierTelemetry` (on `PlacementDecision.Tier`, `HookPlacement.Tier`, structured daemon logs, and `PlacementStatus.TierStats`) and appends a plain reason showing `source jev` or `source rules`, tier, confidence (when Jev answered), latency, cache status, and change/confirmation or fallback reason. Prompts and EveryAPI credentials never enter reasons, errors, logs, or telemetry. Worker daemons classify once and forward `TierDecision` on `PlacementPlaceRequest` so the control computer preserves it without re-calling Jev.
- **Cross-platform EveryAPI credential lookup.** `everyAPIRelayKey` checks `EVERYAPI_CREDENTIALS`, then `$XDG_CONFIG_HOME/everyapi/credentials.json` or `$HOME/.config/everyapi/credentials.json` (matching the `everyapi` CLI on macOS and Linux), then `os.UserConfigDir`.

## Alternatives considered

- **Keep Jev disconnected and expand keyword regexes**: zero network dependency and zero latency, but phrasing variations easily miss fixed regexes and cause light tasks to occupy large hosts or heavy tasks to land on 4-core nodes.
- **Make Jev strictly asynchronous (never wait on cache miss)**: avoids up to 2 seconds on the first ambiguous request, but the first dispatch of any novel prompt would always miss Jev and never benefit from tier refinement unless repeated identically. A hard 2-second ceiling with immediate rule fallback keeps worst-case overhead bounded while refining first-time ambiguous prompts.
- **Let the control computer re-classify worker requests**: avoids adding `TierDecision` to `PlacementPlaceRequest`, but would lose the local `kaji.yaml` lookup on the worker host and risk duplicate Jev calls or mismatched tiers.

## Consequences

- Ambiguous first-time prompts add up to the Jev call latency (bounded at 2 seconds) before host reservation; deterministic prompts and cache hits stay sub-millisecond.
- When EveryAPI credentials are absent or EveryAPI is slow/unreachable, placement degrades cleanly to deterministic rules with explicit fallback telemetry and zero impact on availability or safety.
- Rule-matched reasons use fixed category descriptions (`a heavy-work rule matched`, `a light-work rule matched`) rather than quoting prompt substrings, eliminating accidental prompt leakage into status strings.
- Verified with unit and multi-host server integration tests (`classifier_test.go`, `jev_test.go`, `placement_tier_test.go`) and live fleet acceptance dispatching ambiguous light, standard, heavy, and fallback tasks.
- `TestLiveJevPlacement` (`packages/daemon/server/placement_jev_live_test.go`) repeats the acceptance against the real `jev-latest` when `KAJI_LIVE_JEV=1` and `EVERYAPI_CREDENTIALS` are set: empty hosts take one task each, full ones get no more, two queued tasks make the pool create one node for both, and work that Jev calls heavy gets a node with 8 cores. Another daemon stands for the cloud machine, so it proves the decision to grow and not that a cloud delivers a machine. It is skipped otherwise, as it needs an account and the answers are a model's.
