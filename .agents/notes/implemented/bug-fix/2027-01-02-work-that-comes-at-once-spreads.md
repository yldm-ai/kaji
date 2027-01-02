# Agent Note: Work that comes at the same moment spreads over the hosts

Status: implemented

## Problem

On 2027-01-02 three daemons with 4 sessions each and equal load got six tasks with `--on auto` at the same moment. One host got 4, one 2 and the third none, in each of five tries. The same six tasks a second apart gave 2 each.

A host counts work from the moment it reserves room for it. Until its answer was back, no other placement knew of that work, so all of them chose from the same readings. With [the decision by Jev](../architecture/2027-01-02-jev-decides-auto-placement.md) that gap grew from milliseconds to the 200 to 350 ms of the question, and equal prompts even shared one answer. Only the limit of sessions of the crowded host sent the rest elsewhere.

The explanation was wrong too: of equal hosts it said "listed later", while [they take turns](../architecture/2026-12-30-no-model-decides-where-work-runs.md).

## Decision

- **Work claims a host in the same step in which it reads the order** (`placement.Claim`). The order, and with it the question to Jev, counts claims like reservations. The claim moves with the host that is asked and ends when that host has reserved room, refuses, or the work waits.
- **A claim only changes the order.** A host whose slots are all claimed comes last and is still asked. Whether it has room is for its own gauge to say, so a claim that comes to nothing costs no wait and no cloud node.
- **An answer that is out of date is settled by the rules** (`Claim.Settle`). When the chosen host got other work since the question was asked, or when waiting work goes by an answer from an earlier look, the least loaded host of the same kind takes the work. Same kind means cloud or not, overflow or not, equally suited to the tier, and the same labels. Constraints and the kind of host stay as Jev chose them.

- **The order counts what new sessions are expected to take** (`expectedScore`). The CPU shows a session only after about a minute. Free slots counted reserved and starting sessions from the beginning, but the load went before the slots, so a host at 60% got three tasks before one at 62% got any.

## Alternatives considered

- **One placement at a time**: no claims are needed. A reservation may fetch the base branch for 45 seconds and Jev may take 2, and everything behind it would wait.
- **Ask Jev again when the loads have changed**: its choice would stand. With n tasks at once the last one asks n times, and each question costs time and money for what is only arithmetic among equal hosts.
- **Leave out hosts whose slots are all claimed**: shorter order. A claim can end in a refusal, and the work would have waited or started a cloud node for nothing.
- **Settle over all hosts**: an even better spread. Work that Jev sent to a host for its labels or to a cloud node would end up somewhere else only because two tasks came together.

## Consequences

- Tasks at the same moment ask Jev one question each where equal ones shared an answer, as they see different loads.
- The load that the status shows stays the measured one. Where the order differs from it, the explanation names the sessions that just went to the other host.
- While a host clones the project for one task, that task is counted there.

## Verification

`TestPlacementSpreadsWorkThatComesAtOnce` places six tasks at once on three daemons, and fails with 1, 1 and 4 when claims are not counted. `TestClaimsSpreadWorkThatComesAtOnce` and `TestSettleSpreadsOneAnswerOverEqualHosts` cover the order and the kinds of hosts, and `TestALittleLessLoadDoesNotDrawAllWork` the sessions that no reading shows yet.

On 2027-01-02 builds before and after ran as three daemons on one Linux computer, with the real Jev. Before, six tasks went 4, 2 and 0 three times. After, they went 2, 2, 2 three times, with up to 5 points of CPU between the hosts, and nine went 3, 3, 3. With claims alone, two points were enough for 3, 3, 0. Six tasks that waited for hosts which opened one after another went 3, 2, 1, and four tasks at once with a real agent 2, 1, 1. The three daemons shared one CPU, so this says nothing about hosts of different sizes, and no cloud node took part.
