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

## Optional task classification

Rules are the authoritative fallback. They inspect explicit request fields such as provider, required tools, kubeconfig, OS/architecture selectors, repository, and declared resource class. An optional classifier may run asynchronously only for ambiguous requests and may return a bounded, versioned classification cached by a normalized request key.

The classifier is advisory. On a cache miss, timeout, invalid response, quota failure, or conflicting result, placement proceeds immediately with rules. The result cannot bypass host capabilities, capacity caps, cordons, migration safety, budgets, or GCP → Azure → AWS provider order. A classifier outage therefore reduces optimization, never availability or safety.

## Explainability and telemetry

Every decision records duration, rule/classification source, cache age or fallback reason, selected host/provider, and a plain-language reason. Prompts, credentials, and private session content are excluded. The UI and API expose the same daemon-produced decision so fleet views do not invent their own placement logic.
