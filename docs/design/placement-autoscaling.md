# Deterministic placement and autoscaling

Placement sizing and autoscaling are daemon control-plane decisions. They must be deterministic, bounded, and independent of agent sessions.

## Critical path

The daemon handles a placement request in this order:

1. Take the latest host snapshot.
2. Apply `PlacementConfig.Effective` to derive CPU, memory, disk, and session caps.
3. Calculate free slots from measured resources, running sessions, reservations, and starting sessions.
4. Filter offline, stale, cordoned, tainted, incompatible, and capability-incomplete hosts.
5. Order the remaining hosts by load, free slots, running sessions, then deterministic round-robin tie state.
6. Atomically reserve capacity. If none fits, persist the request and grow the approved cloud pool.

This path must not call an agent session, start a provider turn, wait for a prompt, or call an LLM. A healthy implementation should complete the local decision in milliseconds; cloud API latency is asynchronous work after the decision and never blocks sizing correctness.

## Autoscaling

Queued demand invokes the cloud pool using configured preference, defaulting to GCP, then Azure, then AWS. Growth is serialized and budget checked. Provider offers return alternate zones; a capacity failure cleans up the failed attempt and retries the next zone. A node is not considered capacity until it is ready, joined, and visible to placement.

## Optional task classification with TypeSafe Jev

Rules are the authoritative fallback. They inspect explicit request fields such as provider, required tools, kubeconfig, OS/architecture selectors, repository, and declared resource class. An optional TypeSafe Jev classifier may run asynchronously only for ambiguous requests and may return one of `light`, `standard`, or `heavy` plus a confidence in a strict typed response. The daemon contract is `placement.JevDecision`; unknown tiers, confidence below 0.75, invalid confidence, and responses over 500 ms are rejected.

The OpenRouter adapter should use the Chat Completions decisions endpoint with a strict JSON Schema `response_format`, a small fixed model/output budget, and `provider.require_parameters: true`. The schema should contain only the closed tier enum and confidence; it must not expose budget, cap, provider, or host-selection fields. OpenRouter documents this structured-output shape and notes that provider enforcement varies, so the daemon must validate the decoded response itself: [structured outputs](https://openrouter.ai/docs/guides/features/structured-outputs), [API reference](https://www.openrouter.ai/docs/api_reference/overview), and [provider routing](https://openrouter.ai/docs/guides/routing/provider-selection).

The latency policy is: target a cached or local answer in 70 ms, hard-cancel remote Jev at 500 ms, and immediately use rules on timeout. A low-confidence or malformed response also falls back to rules. The fallback is not a degraded safety mode: CPU, memory, disk, session caps, reservations, cordons, capabilities, cloud budgets, and GCP → Azure → AWS order remain deterministic daemon decisions in every case.

The classifier is advisory. On a cache miss, timeout, invalid response, quota failure, or conflicting result, placement proceeds immediately with rules. The result cannot bypass host capabilities, capacity caps, cordons, migration safety, budgets, or GCP → Azure → AWS provider order. A classifier outage therefore reduces optimization, never availability or safety.

The implementation boundary is `placement.JevClient`. It reads the daemon-only internal secret named `OpenClaw openrouter API Key`, posts to OpenRouter Chat Completions with strict JSON Schema and `provider.require_parameters`, and returns only a typed tier/confidence result. Missing credentials, HTTP errors, malformed output, low confidence, and the 500 ms deadline return the caller's rule fallback. The key is never included in errors, results, logs, or telemetry.

## Explainability and telemetry

Every decision records duration, rule/classification source, cache age or fallback reason, selected host/provider, and a plain-language reason. Prompts, credentials, and private session content are excluded. The UI and API expose the same daemon-produced decision so fleet views do not invent their own placement logic.
