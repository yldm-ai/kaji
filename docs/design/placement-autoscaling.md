# Deterministic placement and autoscaling

Placement sizing and autoscaling are daemon control-plane decisions. They must be deterministic, bounded, and independent of agent sessions.

## Critical path

The daemon handles a placement request in this order:

1. Take the latest host snapshot.
2. Apply `PlacementConfig.Effective` to derive CPU, memory, disk, and session caps.
3. Calculate free slots from measured resources, running sessions, reservations, and starting sessions.
4. Filter offline, stale, cordoned, tainted, incompatible, and capability-incomplete hosts.
5. Take the tier of the work from the request, `kaji.yaml` or fixed words of the prompt (`placement.RuleTier`). Order the remaining hosts by how their cores suit the tier, load, free slots, running sessions, then deterministic round-robin tie state. A host that is too small counts as having room only when the pool cannot make a larger node.
6. Atomically reserve capacity. If none fits, persist the request and grow the approved cloud pool by a node of that tier.

This path must not call an agent session, start a provider turn, wait for a prompt, or call an LLM. A healthy implementation should complete the local decision in milliseconds; cloud API latency is asynchronous work after the decision and never blocks sizing correctness.

## Autoscaling

Queued demand invokes the cloud pool using configured preference, defaulting to GCP, then Azure, then AWS, and for light work to Azure, then GCP, then AWS. Growth is serialized and budget checked. Provider offers return alternate zones; a capacity failure cleans up the failed attempt and retries the next zone. A node is not considered capacity until it is ready, joined, and visible to placement.

## Optional task classification with TypeSafe Jev

Rules are the authoritative fallback. They inspect explicit request fields such as provider, required tools, kubeconfig, OS/architecture selectors, repository, and declared resource class. An optional TypeSafe Jev classifier may run asynchronously only for ambiguous requests and may return one of `light`, `standard`, or `heavy` plus a confidence in a strict typed response. The daemon contract is `placement.JevDecision`; unknown tiers, confidence below 0.75, invalid confidence, and responses over 2 seconds are rejected.

The EveryAPI adapter uses the native `/v1/systemone` endpoint with model `jev-latest`. It sends one typed `choice` question with only `light`, `standard`, and `heavy` criteria, then validates `answers.tier.choice` and `answers.tier.confidence`. The question must not expose budget, cap, provider, or host-selection fields.

The latency policy is: target a cached or local answer in 70 ms, use `jev-latest` with a hard 2-second deadline, and immediately use rules on timeout. A low-confidence or malformed response also falls back to rules. The fallback is not a degraded safety mode: CPU, memory, disk, session caps, reservations, cordons, capabilities, cloud budgets, and GCP → Azure → AWS order remain deterministic daemon decisions in every case.

The classifier is advisory. On a cache miss, timeout, invalid response, quota failure, or conflicting result, placement proceeds immediately with rules. The result cannot bypass host capabilities, capacity caps, cordons, migration safety, budgets, or GCP → Azure → AWS provider order. A classifier outage therefore reduces optimization, never availability or safety.

The implementation boundary is `placement.JevClient`. It calls EveryAPI with `jev-latest` and reads only the local EveryAPI relay credential through the CLI credential path; no OpenRouter key is required. It returns only a typed tier/confidence result. Missing credentials, HTTP errors, malformed output, low confidence, and the 2-second deadline return the caller's rule fallback. The credential is never included in errors, results, logs, or telemetry. Acceptance retains a preview comparison as a regression guard: preview's measured 0.64–0.79 confidence is evaluated against the same confidence gate, while the 10-sample latest benchmark is 0.94–0.97 confidence with a 0.97-second average.

## Explainability and telemetry

Every decision records duration, rule/classification source, cache age or fallback reason, selected host/provider, and a plain-language reason. Prompts, credentials, and private session content are excluded. The UI and API expose the same daemon-produced decision so fleet views do not invent their own placement logic.
