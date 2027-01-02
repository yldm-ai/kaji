# Agent Note: TypeSafe Jev decides automatic placement by default

Status: implemented

## Problem

After [Jev classifies ambiguous work tiers](../feature/2026-12-30-jev-classifies-ambiguous-work-tiers.md), automatic placement (`kaji run --on auto`) still selected hosts solely with deterministic load rules (`Placer.Order` + `OrderFor`). Jev was only asked for an advisory compute tier (`light`/`standard`/`heavy`) on ambiguous prompts, never saw host real-time CPU, memory, or free slots, and never received task locality constraints. As a result, pure-code tasks did not default to cloud nodes via Jev, and tasks requiring local `bw` credentials, local files, a physical Windows machine, macOS iOS Simulator, or Gitea intranet access could be misrouted onto ephemeral cloud nodes unless the user manually passed `--on <host>`.

## Decision

This note partially supersedes [No model decides where work runs](2026-12-30-no-model-decides-where-work-runs.md) for `--on auto` host and constraint selection, and extends [Jev classifies ambiguous work tiers](../feature/2026-12-30-jev-classifies-ambiguous-work-tiers.md):

- **Automatic placement (`--on auto`) defaults to TypeSafe Jev (`jev-latest`).** For every movable placement on the control computer, `chooseHost` calls `TierClassifier.DecidePlacement` -> `JevClient.DecidePlacement` (`POST https://api.everyapi.ai/v1/systemone` with `model: "jev-latest"`, authenticated with the local EveryAPI `relay_key`—never `jev-preview` and never a separate OpenRouter key). Worker daemons forward requests to the control computer without pre-calling Jev, so the control computer runs one unified decision with the full fleet view.
- **Jev receives task locality constraints and live host metrics in one call.** The sanitized `PlacementInput` JSON state and typed `questions` (`constraint`, `host`, and optionally `tier`) pass:
  - Closed-set task locality constraints (`protocol.TaskConstraint`: `none`, `bw_credentials`, `local_files`, `windows`, `ios_simulator`, `gitea_intranet`).
  - Each eligible candidate host's live CPU% vs cap, memory% vs cap, free slots, running/reserved/queued sessions vs max sessions, core count, OS/arch, cloud/overflow/control/asking-host role, and custom labels.
  - Explicit `--tier` or `kaji.yaml` `cloud.tier` when provided (preserving deterministic tier precedence while still asking Jev for constraint and host).
- **Hard locality guardrails and deterministic safety caps remain non-overridable.**
  - Any accepted non-`none` constraint (`bw_credentials`, `local_files`, `windows`, `ios_simulator`, `gitea_intranet`) immediately filters out all `Cloud` hosts (`HostMatchesConstraint`), pins OS-specific tasks to matching physical hosts (Windows -> `os=windows`, iOS Simulator -> `os=darwin`, local files -> requesting local host), and blocks `growCloud` (`AllowsCloudGrow() == false`).
  - Operator-configured `cloud_pool.overflow_only`, host CPU/memory/disk/session caps, reservations, labels, taints, cordons, and cloud budgets remain deterministic daemon rules that Jev can never override.
  - Tier acceptance is decoupled from host+constraint acceptance: low tier confidence only falls back `tier` to deterministic rules without discarding a high-confidence host/constraint decision.
- **Explicit fallback reasons are always recorded and logged.** Any missing EveryAPI credential, timeout (`2s`), cancellation, HTTP error, invalid JSON/host/constraint, or confidence below `0.75` falls back immediately to deterministic `Placer.Order` + `OrderFor` rules. Every placement logs `"placement decision"` and `"placed new work"` (and `"placement fell back to rules"` at `Warn` on fallback) in `daemon.log`, appends a secret-free summary to `PlacedBecause`, and populates `PlacementDecision.Jev`, `HookPlacement.Jev`, and `PlacementStatus.JevStats`. Prompts and credentials never enter reasons, errors, logs, or telemetry.
- **Waiting work keeps its constraint.** An accepted constraint is a property of the task, so `placeJob` holds it until a host takes the work. Before, every change of a load by one percent asked Jev again, about every three seconds, and one failed answer dropped the constraint: a Windows task that waited for the Windows computer started on a Linux host. Jev is asked again only when the set of hosts changes or after 30 seconds, and not while the constraint leaves at most one host.

## Alternatives considered

- **Keep host selection 100% deterministic and encode constraints via regex keyword lists**: zero latency and zero network dependency, but brittle against bilingual (Chinese/English) and paraphrased task prompts (e.g., implicit credential fetches or Windows desktop checks) and unable to weigh constraint intent alongside live CPU/memory/slot metrics.
- **Use an LLM chat model or OpenRouter API**: flexible reasoning, but requires a separate OpenRouter API key, adds higher tail latency and cost, and returns unstructured text without calibrated closed-set probabilities. TypeSafe Jev (`jev-latest`) reuses the existing EveryAPI `relay_key`, returns calibrated choice confidences in ~200–350ms, and enforces a closed-set output schema.
- **Require all three Jev questions (`constraint`, `host`, `tier`) to pass 0.75 confidence together**: simpler gating, but Jev's parallel `tier` head occasionally scores 0.40–0.72 on credential or Windows prompts even while `constraint` and `host` score 0.98–1.00. Decoupling tier fallback preserves accurate locality pinning while keeping conservative tiering.

## Consequences

- **Benefits**: Pure-code `--on auto` work routes through TypeSafe Jev (`jev-latest`) onto the least-loaded cloud node using live CPU, memory, and free slots; tasks needing `bw` credentials, local files, Windows physical machines, iOS simulators, or Gitea intranet are pinned off cloud to the matching local host; every decision and every rules fallback is visible in `daemon.log`, CLI output, and `PlacementStatus`.
- **Costs**: First-time movable placements add one bounded `jev-latest` round-trip (~200–350ms typical, capped at `2s`). When EveryAPI is unreachable or unconfigured, placement immediately falls back to deterministic rules and emits a warning log.
- **Supersession scope**: [No model decides where work runs](2026-12-30-no-model-decides-where-work-runs.md) still governs deterministic caps, reservations, cordons, cloud budgets, equal-load rotation, and fallback ordering; [Jev classifies ambiguous work tiers](../feature/2026-12-30-jev-classifies-ambiguous-work-tiers.md) still governs `TierClassifier.Classify` and tier criteria.

## Verification

- Unit tests in `packages/daemon/fleet/placement/placement_advisor_test.go` verify all 6 task constraints, live CPU/memory/free-slot payload encoding, `jev-latest` model enforcement, cloud-blocking hard guardrails, `overflow_only` preservation, all fallback categories (`no_credential`, `timeout`, `http_status`, `low_confidence`, `invalid_host`, `invalid_constraint`), and zero secret/prompt leakage.
- Multi-host server integration tests in `packages/daemon/server/placement_tier_test.go` verify end-to-end routing across darwin control, Windows worker, and cloud nodes, worker-to-control single Jev evaluation, cordon non-override, and structured `daemon.log` output.
- Live acceptance test `TestLiveJevPlacement` (`packages/daemon/server/placement_jev_live_test.go`) runs against real `https://api.everyapi.ai/v1/systemone` (`jev-latest`) to verify pure-code -> cloud, `bw` credentials -> `mac-studio`, and Windows -> `pc-win11`, capturing real daemon logs.
