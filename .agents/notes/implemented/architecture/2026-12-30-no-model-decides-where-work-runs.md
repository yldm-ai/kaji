# Agent Note: No model decides where work runs

Status: implemented

## Problem

An audit of placement and autoscaling on 2026-12-30 asked whether hosts share work fairly, and whether a model should help to judge how heavy a task is. Hosts that were equal in everything were always taken in the order of the list, which begins with the control computer, so idle hosts of the same size got work one after another only once their readings differed. For the model there was a wish, but no rule for what it may touch.

## Decision

- **Placement and the growth of the cloud pool are rules in the daemon.** From the readings to the reservation, and from the queue to `Manager.Grow`, no agent session, prompt or model is asked. The answer comes from numbers at hand, and creating a machine goes on beside it.
- **Equal hosts take turns** (`Placer.NoteChosen`, `tieRankLocked`). The turn goes on after the host that accepted a reservation last, not after one that refused. Only exact ties rotate, so a less loaded host still comes first ([the order](../bug-fix/2026-12-26-placement-counts-the-load-now.md)).
- **A classifier of tasks may only advise.** `placement.JevClient` returns one of three tiers with a confidence, and `AcceptJevDecision` refuses unknown tiers, a confidence below 0.75 and answers after 2 seconds. It may refine the tier that rules have chosen. It must never override limits, labels, taints, cordons, budgets or the order of the providers, and placement must never wait for it.
- **The classifier advises only on ambiguous task tiers.** Deterministic rules ([Work has a tier](../feature/2026-12-30-work-has-a-tier.md)) run first; when they are ambiguous, `placement.TierClassifier` consults `placement.JevClient` with caching, a 2-second hard timeout, a 0.75 confidence gate, and immediate rule fallback ([Jev classifies ambiguous work tiers](../feature/2026-12-30-jev-classifies-ambiguous-work-tiers.md)). `docs/placement-autoscaling.md` describes the full flow and boundaries.
- **Partial supersession (2027-01-02):** For `--on auto` host and locality-constraint selection, [TypeSafe Jev decides automatic placement by default](2027-01-02-jev-decides-auto-placement.md) now routes eligible hosts through `jev-latest` with live CPU/memory/slot metrics and hard locality guardrails, while retaining deterministic caps, cordons, budgets, equal-load rotation, and immediate rule fallback from this note.

## Alternatives considered

- **Let a session or a model choose the host**: it could read the task and know that a test suite needs a large machine. It takes seconds, costs money, can be down or out of quota exactly when much work waits, and nobody can work out afterwards why it chose a host.
- **Choose at random among equal hosts**: no state to keep. The host that `kaji cluster load` calls next would then not be the one that gets the work.
- **A chat model for the tier**: any provider would do. Its answer is free text that has to be parsed and carries no confidence. The decision model answers with a choice and one: in 10 samples `jev-latest` took 0.97 seconds on average at a confidence of 0.94 to 0.97, and the preview model 1.57 seconds at 0.64 to 0.79, which is why the limit is 0.75.

## Consequences

- The same readings give the same host, except for the turn among equals.
- A heavy task whose prompt has none of the known words counts as standard until its load shows in the readings.
- The classifier is code that is built and tested without being used. If nobody connects it, it can go.
- The audit read the code and ran no check on running hosts or with real cloud accounts. What it could not try is in [issue 1851](https://github.com/yldm-ai/kaji/issues/1851).

## Verification

`TestPlacerRotatesEqualLoadAfterReservation` covers the turn, and `jev_test.go` and `tier_test.go` what the classifier accepts.
