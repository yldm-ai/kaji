# Agent Note: Live acceptance is recorded on the exact head

Status: implemented

## Problem

The repository had CI that was manually started and had no merge check tying a pull request to a real-machine acceptance after rollout. A passing build or an older acceptance could therefore be mistaken for evidence for the current pull-request head. There was also no automatic repair handoff when acceptance failed, and the review queue had no feature freeze at twenty items.

## Decision

The repository uses three GitHub workflows and one trusted shell check. `acceptance-merge-gate.yml` runs from trusted metadata, never executes pull-request code, and publishes a `live-acceptance` commit status on the exact PR head SHA. Missing evidence leaves that status pending; only an explicit failed acceptance or a policy rejection makes it failure. A passed status requires the `live-accepted` label plus a marker containing the head SHA, written by `github-actions[bot]`. `record-live-acceptance.yml` verifies that the rolled-out SHA is still the PR head before recording pass or failure. A later push therefore invalidates the evidence automatically.

A failure is bound to its head SHA by a marker in the same way, so a push after it returns the gate to pending. Recording a failure rechecks the gate, because labels and comments made with `GITHUB_TOKEN` start no workflow and the status of an earlier pass would otherwise stay. It also dispatches `acceptance-repair.yml` once; the gate itself never does, or every push and comment would dispatch it again. The repair workflow removes stale acceptance, adds `acceptance-failed`, comments the reason, and assigns the PR back to its author. Normal pending acceptance, feature freeze, and the #1835 exclusion do not dispatch repair. The recording and repair workflows create the acceptance labels if the repository does not have them. Open PRs labelled `in-review` (or `status:in-review`) are counted; once the count reaches 20, feature PRs are rejected by the gate. PR #1835 is an explicit merge-train exclusion.

Since 2027-01-02 no push, pull request or comment starts the gate or CI ([2026-12-26-releases-start-by-hand](2026-12-26-releases-start-by-hand.md)). `record-live-acceptance.yml` starts the gate after each record, and `gh workflow run acceptance-merge-gate.yml -f pr=<number>` checks again by hand. A head without a record therefore has no status instead of a pending one. The status `live-acceptance` must not be a required check on `main`, because no pull request could merge before somebody starts a workflow. On the daemon side, [new work pauses while In Review is over the limit](2027-01-02-review-limit-pauses-new-work.md) also holds new branches from sessions, the control center and project boards once more than `acceptance.reviewLimit` tasks wait on the task board.

## Alternatives considered

- Running the acceptance workflow with `pull_request` and checking out the PR would make the gate simpler, but it would expose write-capable credentials to fork code. Trusted metadata plus a checkout of `main` keeps the gate script and mutation steps out of the PR execution boundary.
- Binding acceptance only to a label would be easy to operate, but a label can remain after a new push. The SHA marker, bot-author check and head verification prevent that stale-evidence bypass.
- Automatically editing source code after failure was rejected: the repair handoff is explicit and reviewable, while the merge gate remains deterministic and does not create an AI-authored change.

- Starting the gate on every pull-request event and comment kept a pending status on each head. It took a runner for every push, label and comment, and nothing on GitHub required the status.

## Consequences

A recorded acceptance is auditable and bound to one head, and a failed one has a repeatable repair path. Nothing on GitHub stops a merge without it: whoever merges has to look. The feature freeze at twenty items is also checked only when the gate runs. The note and workflow checks require Node 22.18 or newer locally.
