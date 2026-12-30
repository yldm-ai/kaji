# Agent Note: Unsaved work does not keep a cloud node for good

Status: implemented

## Problem

An idle cloud node with one uncommitted file, unpushed commit or stash was never destroyed. The rule in [the daemon owns cloud nodes](../feature/2026-12-26-daemon-owns-cloud-nodes.md) protects work that exists nowhere else, but nobody had to act on it: the node only said "Kept for work that exists nowhere else" in `kaji cloud list` and went on costing money. Agents leave such files behind all the time. A `c7i.2xlarge` in Tokyo is 0.4494 USD per hour, about 10.79 USD per day, before its disk.

## Decision

The owner copies the unsaved work to its own computer, checks the copy, and then destroys the node. `packages/daemon/fleet/cloud/salvage.go` does this for the owner, `packages/daemon/server/cloud_salvage.go` packs on the node.

- **Two idle hours, or the node's idle time if that is longer** (`unsavedIdle`). A session with uncommitted files often waits for an answer, so this is more than the 30 minutes of a node without unsaved work. `--idle never` still keeps a node for good. A node of the pool with a full disk [goes after its usual idle time](2026-12-30-full-cloud-nodes-are-replaced.md).
- **An update of Kaji is no activity.** The node says how long ago a session last changed, and not since when its daemon runs. It used to count the start too: on 2026-12-30 rollouts restarted every node more often than each two hours, so nodes with unsaved work never became due, and two of them had stayed since 2026-12-27 and 2026-12-28.
- **The node is held first**, as before every destruction. Then `cloud.salvage.create.request` packs everything into one archive, the owner reads it over the SSH access it has, and compares size and SHA-256. The hold ends by itself after two minutes, so the owner holds and asks again after the copy, and a session that changed since the start keeps the node.
- **The work itself is compared too.** A dev server, a script or somebody over SSH changes files without a session. The node says with the archive what state its unsaved work had before the packing began, a hash over the branches, the stashes and the files of each checkout, and of a folder that is no repository the size and time of each file. After the second hold the owner asks for the state again (`cloud.salvage.state.request`), and another one keeps the node until the next try. A node from before this answers without a state and is handled as before.
- **One packing at a time.** After a lost connection the owner may ask again while the first packing still runs, and both would write the same folder and the same refs. The second one is refused.
- **Work inside a submodule counts**, at any depth: commits that no remote has, stashes, and changes. It keeps a node from being destroyed without a copy, and such a checkout is copied as a whole folder.
- **Repositories in folders that Git ignores count too**, found by the same search as before the removal of a worktree (`NestedRepositories`). Each is a place of its own with its own bundle, so the checkout around it is not copied whole with its `node_modules`. The repository's own worktrees in such a folder are skipped, as they answer for themselves. When a folder cannot be searched, because it cannot be read or there are more than 250,000, nothing says what is missing and the copy fails.
- **A repository is a Git bundle**: all branches, and below `refs/kaji/salvage` each worktree's commit, its uncommitted and untracked files, what is staged, and every stash, without what a remote has. Files that Git ignores are left out, as they never counted as unsaved work.
- **What a bundle cannot hold is copied as whole folders**: LFS content, submodules, repositories inside a checkout, files that Git was told to skip, and folders that are no repository. If the folders do not have all of it either, because the object store lies elsewhere, packing fails.
- **A failure keeps the node.** The reason is in its detail, `cloud.step_failed` is sent once, and it is tried again after 30 minutes, then after 1, 2, 4 and at most 6 hours, since an attempt can move 8 GB. Another reason, a session that ran since and a restart of the owner's daemon start at 30 minutes again. A node whose daemon does not know the request yet fails in the same way until it is updated.
- **Archives are at most 8 GB** and are in `cloud-salvage` in the daemon's home, readable by its user only. The path is in the log and in `cloud.salvaged` of the `cloud.destroyed` event. Nothing deletes them.

## Alternatives considered

- **Push to a branch of the remote**: the work would be where the team looks for it, with no file to care for. A push publishes what nobody has looked at, uncommitted files with secrets included, and in a public repository to everyone. It also does nothing for folders without a remote, or when the node may not push.
- **Stop the machine instead of destroying it**: AWS and Google Cloud can, and nothing has to be copied. The disk of 100 GB goes on costing about 10 USD per month for each node, and the work stays out of reach until somebody starts it.
- **Destroy after a longer time without a copy**: simple, and most leftovers are worthless. The daemon cannot tell which are not.
- **Ask an agent on the node to commit and push**: it knows what the files are for. It costs tokens, can fail in many ways, and the machine runs on meanwhile.

## Consequences

- An idle node costs at most about two hours more for unsaved work, as long as the copy succeeds.
- The copies use disk space on the owner's computer until someone deletes them.
- `kaji cloud destroy` without `--force` still refuses a node with unsaved work, and a node stopped for the budget keeps its work until it runs again.

## Verification

- `packages/daemon/fleet/cloud/salvage_test.go` covers the time limit, a damaged or partial copy, work that starts during the copy, a file that is saved during it, and the pauses between attempts.
- `packages/daemon/repo/git/salvage_test.go` restores a bundle into a fresh clone; `TestCloudSalvage` and `TestCloudSalvageFindsRepositoriesThatGitIgnores` in `packages/daemon/server` unpack what a real daemon packed.
- `TestCloudActivity` checks that a node whose daemon just started was quiet for longer than that.
- No run has used a real cloud account.
