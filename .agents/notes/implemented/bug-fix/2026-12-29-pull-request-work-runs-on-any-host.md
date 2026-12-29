# Agent Note: Work on a pull request runs on any host

Status: implemented

## Problem

On 2026-12-29 two tasks of `kaji run --on auto --worktree-mode checkout-pr` stayed queued on mac-studio, whose CPU was at its cap. Of every other host the log said "the work can only run on this host", and no cloud node was created although the pool was on and had spent 7 of 500 USD.

`describeMove` decides whether other hosts are asked, and it kept back every request that names a pull request. The pool is asked only for work that can leave, so it was never asked either. The rule was meant for refs and branches that may exist on one computer only. The head of a pull request is on the remote.

## Decision

- **A pull request can be placed on any host**, checked out or branched off, and the pool makes a node for it like for a new branch. A branch or a ref named without a pull request stays, since it may not be pushed. So does work with a parent workspace, a profile or an uploaded file.
- **The base commit does not count for it.** `HostReserveRequest.ChangeRequest` tells the host, which then does not compare its base branch. A host without the project clones it, whatever the asking checkout has not pushed.
- **The asking daemon looks the pull request up and sends the answer along** (`CreateWorkspaceRequest.ChangeRequestHead`). A host asks the forge itself first, and uses what it was told when it cannot. A node with a deploy key has no `gh` account. It would check out an untrusted `pr-<n>` that pushes to a branch of that name, and refuse a request that names GitHub.
- **Only another daemon may send that answer.** It says whether the code comes from a fork, which decides whether its scripts run. It is dropped from any other client, and it is not part of what an idempotency key stands for, because the forge may answer one attempt and not the next.

- **Not when the pull request belongs to another remote than `origin`.** The other host finds the project by its origin, where the number is another pull request.
- **A repository checks out one pull request at a time** (`lockPullCheckout`). In the first live run several tasks on one pull request reached a node together, all found its branch name free, and only the first could fetch into it.

## Alternatives considered

- **Turn the pull request into its branch before placement**: hosts would need no new field. The head of a fork is no branch of the origin, and the workspace would lose the number and the hold on its scripts.
- **Ask the pool also for work that cannot leave**: the node would come up, cost money and get nothing.
- **Place checked-out branches as well**: the same wait exists there. The branch has to be compared with the remote first, as another host would start from an older state without a word.

## Consequences

- A host that predates the field compares the base commit as before. It takes the work unless the asking checkout has commits on its base branch that were not pushed.
- Work that was queued before an update can leave after it, because the next daemon looks at the stored request again.
- On a cloud node the pull request of a fork can be read and not pushed to, since the node has access to the project's repository only.
- Placement asks the forge once for each such task, which takes about a second. When the quota of the account is used up both there and on the host, the checkout is the untrusted `pr-<n>` as before.

## Verification

`TestPlacementGivesPullRequestsToAnyHost` places pull requests from a full host with an unpushed commit, and `TestPoolMakesANodeForWaitingWork` has the pool make a node for one. Both time out without the change. `TestCreateWorktreeTakesTheHeadItIsTold` covers a host whose `gh` is not signed in, for a branch of the repository and for a fork, and `TestCreateWorktreesOfOnePullRequestTogether` six checkouts at once.

On 2026-12-29 mac-studio ran the release 0.2.3.110 with this change. Tasks on pull request 1632 went to a cloud node, macbook-air and pve3. Those that found no slot made the pool create two nodes at Google Cloud, and one that was queued until a node was ready started on `gcp-b33ca7de7efc`, 4 seconds after that was ready. Two more nodes failed at the project's quota of 32 CPUs in all regions.
