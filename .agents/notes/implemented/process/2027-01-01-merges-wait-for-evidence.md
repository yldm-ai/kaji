# Agent Note: Merges wait for evidence, and new work for acceptance

Status: implemented

## Problem

Pull requests were merged on green tests, and nobody had seen the change work on a device or a host. The [live acceptance of 2026-12-30](../../../../docs/reports/2026-12-30-live-acceptance-remaining.md) found 7 of 14 merged pieces without any live evidence and 3 that did not hold. Agents meanwhile started new features faster than anybody could check the old ones, so In Review only grew.

## Decision

The owner decided on 2027-01-01 that a merge needs evidence from a real device or host, that new features pause while more than 20 tasks are In Review, and that Done needs evidence.

- **The project asks for it**, in `acceptance` of its `kaji.yaml`: `evidence` and `reviewLimit`. Other projects that Kaji works on are not touched. The strictest of the checkout, the main checkout and the fetched default branch counts, so a branch cannot lift the rule for itself.
- **Evidence is a section of the description for one commit**: commit, device, steps, `Result: PASS`, and something to look at. `acceptance.Check` in `packages/daemon/repo/acceptance` is the only reader of it. Another commit makes it void.
- **The gate is `git.Service.MergeChangeRequest`**, which the app, `kaji` and the tools of agents all go through. It merges exactly the commit that was tried. Auto-merge stays off, because the forge would also merge what is pushed later. The workflow `acceptance.yml` runs the same reader for merges on GitHub.
- **Above the limit, work on a new branch is held**: what a session asks for, what the control center registers, and the auto-run of project boards. Work on an existing branch or pull request goes on, and so does a repair that names a task In Review or rejected (`--fixes`, `fixesTask`). People are not held.
- **The hold has no state.** Every start counts In Review on the board of the control computer again, so new work goes on by itself.
- **Done takes evidence from after the last rejection**, also when a rejected task is accepted with `task.accept`. That path took the rejection away first and so let the old evidence count again. The [task board](../feature/2026-12-30-the-task-board-is-the-ledger.md) has the other rules of Done.

## Alternatives considered

- **Ask only when files of the phone or the interface changed**: less work for the rest. Such a check ran for a short time on 2026-12-30 and was removed, see [the acceptance in the simulator](2026-12-30-the-phone-app-is-accepted-in-the-simulator.md): names of files do not say what a change shows, and it was red for the wrong ones. This rule is the same for every pull request.
- **Exempt documentation and dependency updates**: nothing of them runs on a device. Each exemption is a way around the rule, and one run of the updated build is cheap. The owner asked for none.
- **Only the check on GitHub**: it also covers merges on the website. It holds nothing until a branch rule names it, which the app of the agents may not set, and it does not exist on other forges.
- **Tell new features from repairs by the title or the prompt**: nothing to name. An agent that writes "fix" would pass. A task on the board or a pull request can be looked up.
- **Queue held work and start it later**: nobody has to ask again. The queue would start dozens of features at once as soon as one task is accepted, on a `main` that has moved on. A note in the backlog does the same without that.
- **A limit for the whole daemon**: simpler to count. Every session that ends enters In Review, so it would stop people who never use the board.

## Consequences

- Merging `main` into a branch makes its evidence void. Try the change last.
- The gate checks that evidence exists and fits the commit, not that it is true. Whoever writes PASS answers for it.
- `gh pr merge` and the website are held only once the rule set of `main` requires the check `Acceptance evidence`.
- A session whose command names a daemon with `--host`, `--home` or `--on <host>` is not held: such a command has no session there. The rule guides agents that keep to it and is no barrier to one that wants around it.
- A session in the directory of another is a part of its work and is not held.
- While the control computer is away, a daemon counts the tasks that it knows itself.
- The limit counts every task In Review, also those without a pull request. Accepting or archiving what is finished makes room.

## Verification

`acceptance_test.go` in `packages/daemon/repo/acceptance` has the descriptions that pass and those that are refused, and the one in `packages/daemon/repo/git` the merges. `review_hold_test.go` covers who is held, and that another daemon goes by the board of the fleet. `TestAutoRunWaitsWhileReviewIsFull` covers the boards and `TestAcceptAfterARejectionNeedsNewEvidence` Done.
