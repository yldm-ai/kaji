# Agent Note: New work pauses while In Review is over the limit

Status: implemented

## Problem

Even with [the live acceptance merge gate](2027-01-01-live-acceptance-merge-gate.md) freezing feature pull requests on GitHub at 20 `in-review` PRs, agents, the control center and project-board auto-run kept starting new branches and sessions faster than existing tasks on the [task board](../feature/2026-12-30-the-task-board-is-the-ledger.md) could be checked and accepted. Work piled up in In Review before a pull request was even opened or labelled.

## Decision

A project can set `acceptance.reviewLimit` in its `kaji.yaml` (20 for Kaji) so the daemon pauses starting new work while more than that many tasks are In Review on the fleet task board.

- **The project opts in via `kaji.yaml`.** Other projects that Kaji works on are untouched unless their `kaji.yaml` declares `acceptance.reviewLimit`. `git.Service.ReviewLimit` reads the checkout, the main checkout and `refs/remotes/origin/<defaultBranch>:kaji.yaml` and takes the strictest positive limit, so a branch cannot lift or raise the rule for itself.
- **Above the limit, new branches are held for automated callers.** When `waiting > limit`, `Daemon.holdNewWork` refuses new worktree branches started by sessions (`CallerSessionID` or `FromSession` over WebSocket, MCP `create_workspace`, and MCP `create_session` with `server_id: "auto"`), by `control register`, and by project-board auto-run (`boards.Ops.ReviewFull`). Connections forwarded over an owner host link (`viaOwnerLink`) skip re-checking because the sending daemon checked already.
- **Repairs and human starts continue.** Work on an existing branch or pull request (`PRNumber`, `CheckoutSource`, `WorktreeAction == "checkout"`), non-worktree workspaces, and repairs naming a task that is In Review or rejected (`--fixes` / `fixesTask`) are allowed. Human starts (CLI or app calls without a caller session) and manual board card starts are not held.
- **The hold is stateless and fleet-wide.** Every start queries the control computer's fleet task board (falling back to the local board on the control computer or when control is unreachable), so new work resumes automatically as soon as enough tasks are accepted or archived.

## Alternatives considered

- **Rely only on the GitHub merge gate's 20-PR feature freeze**: it already exists on `main`. It only runs after a branch is created, implemented and opened as a labelled PR, so agents still spend turns and hosts building new features while the task board's In Review queue grows.
- **Detect new features from the prompt or branch name**: requires no `--fixes` flag. Any agent can bypass it by wording a prompt or branch as a fix; checking a real task ID on the board (`AwaitsAcceptance`) ties repairs to concrete waiting work.
- **Queue held work and drain it automatically once below the limit**: avoids re-issuing commands. A burst of queued features would launch together on a stale `main` as soon as one task is accepted; noting work in Backlog or To Do (`kaji tasks create`) avoids that.
- **Enforce a single global limit for the whole daemon**: simpler than reading `kaji.yaml`. Every ended session enters In Review, so a global default would hold unrelated repositories that do not use the task board workflow.

## Consequences

- Agents and boards stop creating new feature branches once more than 20 tasks are In Review, keeping capacity focused on acceptance and repair until the queue drops back to 20 or fewer.
- A session running `kaji` with `--host`, `--home` or `--on <host>` without a local caller session on that daemon is not held; the hold guides cooperating agents and control-center dispatches rather than acting as a security boundary.
- While the control computer is unreachable, a worker daemon counts only its own local tasks.
- The limit counts all tasks in the In Review column on the fleet board, including tasks without a pull request; accepting or archiving completed items frees capacity.

## Verification

`packages/daemon/repo/git/review_limit_test.go` verifies parsing and that a branch cannot lift or raise `acceptance.reviewLimit`. `packages/daemon/server/review_hold_test.go` verifies session, control-center, repair (`FixesTask`), human-bypass and fleet-wide counting behavior. `packages/daemon/automation/boards/review_full_test.go` verifies board auto-run pausing and resuming.
