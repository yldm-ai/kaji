# Agent Note: A prepared build goes out first

Status: implemented

## Problem

While the hosts get one build, `kaji rollout watch` builds and checks what was merged meanwhile, which takes about 14 minutes. It used that build only when the commit was still the newest one at the end of the rollout. Another merge in between threw it away, and the newest commit started from the beginning. When merges keep coming faster than the checks end, hardly any of these builds reached a host.

## Decision

- **A build that was prepared and passed goes out first, also when something newer was merged.** The newer commit stays pending, and is built while the hosts get the prepared one.
- **It has to lie between what was rolled out last and the pending commit.** A branch can be set back, so git is asked for both. A build that is no longer part of the branch is dropped.
- **The pending commit does not wait anew.** The time since its merge counts on during the rollout, so its build begins as soon as it is due.
- **A prepared build that failed is skipped as before**, and an upload that keeps failing gives way to the newer commit.
- **The upload and the promotion are called up to three times before that**, a minute apart and each with its whole time. On 2027-01-01 one read timeout of GitHub at 02:29 dropped a build that had passed everything, and the next release came out 39 minutes later. A call that used all of its time is not repeated, and neither is the build of the rest of the release.

## Alternatives considered

- **Only build the next commit when merges pause**: with a merge every few minutes that is never, and the hosts would wait longer for the first one.
- **Repeat single requests to GitHub**: the answer to a request can be lost after it worked. The whole publication looks for a finished release and removes its own drafts first, so repeating all of it covers that as well.
- **Hold newer commits back until the upload works**: an outage of GitHub would then stop the hosts that get their builds without it.
- **Stop the build of a commit as soon as a newer one is merged**: that saves the work, but no build gets done either while merges keep coming.

## Consequences

- The newest commit reaches the hosts one rollout later than it could when it was merged just before the end of the last one. `kaji rollout now` on a running watch follows the same order. In return each rollout brings something, and the checks of a commit are used.
- During an outage of GitHub a newer commit waits about two minutes longer, and the time that the calls take.
- The commit of the prepared build is in `state.json` until its own rollout begins, so a watch that is stopped or [goes on in a newer build](../process/2027-01-01-a-watch-goes-on-in-the-newer-build.md) keeps it and its place. The next watch asks the source for that build again, so one that is gone, or that was not made for its target, is built anew. While there is no room for that, hosts that wait for the last build get it and the commit keeps its place (`TestABuildOfAnEarlierWatchWaitsForRoom`). A watch that is stopped while that build is published loses the order: after a start the newest commit is built.

## Verification

- `TestAPreparedBuildGoesOutBeforeANewerCommit` merges a commit after the build of the last one is done, and covers a build that did not pass, a branch that lost the commit, and another watch that goes on. Without the change the prepared build never reaches the host.
- `TestAFailedPublicationIsRepeatedBeforeANewerCommit` merges a commit after one failed upload or promotion, and after an outage that lasts. Without the repeats the first two lose the build.
- `TestChangesListsThePullRequests` asks a repository for the order of commits.
