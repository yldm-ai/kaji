# Agent Note: A prepared build goes out first

Status: implemented

## Problem

While the hosts get one build, `kaji rollout watch` builds and checks what was merged meanwhile, which takes about 14 minutes. It used that build only when the commit was still the newest one at the end of the rollout. Another merge in between threw it away, and the newest commit started from the beginning. When merges keep coming faster than the checks end, hardly any of these builds reached a host.

## Decision

- **A build that was prepared and passed goes out first, also when something newer was merged.** The newer commit stays pending, and is built while the hosts get the prepared one.
- **It has to lie between what was rolled out last and the pending commit.** A branch can be set back, so git is asked for both. A build that is no longer part of the branch is dropped.
- **The pending commit does not wait anew.** The time since its merge counts on during the rollout, so its build begins as soon as it is due.
- **A prepared build that failed is skipped as before**, and an upload that fails still gives way to the newer commit.

## Alternatives considered

- **Only build the next commit when merges pause**: with a merge every few minutes that is never, and the hosts would wait longer for the first one.
- **Stop the build of a commit as soon as a newer one is merged**: that saves the work, but no build gets done either while merges keep coming.

## Consequences

- The newest commit reaches the hosts one rollout later than it could when it was merged just before the end of the last one. `kaji rollout now` on a running watch follows the same order. In return each rollout brings something, and the checks of a commit are used.
- A watch that is stopped while it rolls out loses the order: after a start the newest commit is built. A build that was done by the end of the rollout is kept over a start ([a watch becomes what it rolled out](2026-12-29-a-watch-becomes-what-it-rolled-out.md)).

## Verification

- `TestAPreparedBuildGoesOutBeforeANewerCommit` merges a commit after the build of the last one is done, and covers a build that did not pass and a branch that lost the commit. Without the change the prepared build never reaches the host.
- `TestChangesListsThePullRequests` asks a repository for the order of commits.
