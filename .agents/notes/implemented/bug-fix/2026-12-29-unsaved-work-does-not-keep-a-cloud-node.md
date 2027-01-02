# Agent Note: Unsaved work does not keep a cloud node for good

Status: implemented

## Problem

An idle cloud node with one uncommitted file, unpushed commit or stash was never destroyed. The rule in [the daemon owns cloud nodes](../feature/2026-12-26-daemon-owns-cloud-nodes.md) protects work that exists nowhere else, but nobody had to act on it: the node only said "Kept for work that exists nowhere else" in `kaji cloud list` and went on costing money. Agents leave such files behind all the time. A `c7i.2xlarge` in Tokyo is 0.4494 USD per hour, about 10.79 USD per day, before its disk.

## Decision

The owner copies the unsaved work to its own computer, checks the copy, and then destroys the node. `packages/daemon/fleet/cloud/salvage.go` does this for the owner, `packages/daemon/server/cloud_salvage.go` packs on the node.

- **30 idle minutes, or the node's idle time if that is longer** (`unsavedIdle`), the same as for a node without unsaved work. It was two hours, so that somebody could come back to a session that waits for an answer. On 2026-12-31 three nodes that were idle for 41 to 63 minutes cost 0.69 USD per hour together for that. The work is in the copy, only the conversation is not. Since 2027-01-02 [a session that waits keeps its node for a day](2027-01-02-a-session-that-waits-keeps-its-node.md). `--idle never` still keeps a node for good. A node of the pool with a full disk [goes after its usual idle time](2026-12-30-full-cloud-nodes-are-replaced.md).
- **Commits whose patches a remote has are saved** (`patchesOnRemote`). One of the three nodes was kept for a commit that main had with the same patch ID and another hash. Each local commit needs a match, by `git patch-id --verbatim`, as the default ignores white space. Merges, empty commits and more than 200 commits are not compared and count as unsaved. A squash of several commits does not match either, and its commits are copied. The node fetches the default branch first, at most every 5 minutes, since it does not hear of a merge otherwise.
- **Only turns are activity.** `UpdatedAt` of a session changes with every save, so reading or renaming one started the idle time over. The node now notes when a turn began or ended (`updateGate.lastTurn`). This is not kept over a restart: the owner has the idle time, and misses at most a turn that was shorter than its interval of one minute.
- **An inspection does not count** (`kaji.inspection: true`, `CloudActivity.OnlyInspecting`). It holds the node while its turn runs, and the node goes right after. The label has to be set: Kaji cannot tell such a session by itself. Older owners take its turn for work.
- **A node that is kept for too long shows it**: `OverdueSince` and `CostUSD` of the node in `kaji cloud list`, and the cost in `cloud.step_failed`. A node without unsaved work that three checks in a row could not destroy is reported in the same way; that was only in the log.
- **An update of Kaji is no activity.** The node does not count since when its daemon runs. It used to count the start too: on 2026-12-30 rollouts restarted every node more often than each two hours, so nodes with unsaved work never became due, and two of them had stayed since 2026-12-27 and 2026-12-28.
- **Time in which nobody asked is not idle time, but starts nothing over** (`staleCheck`). The idle time used to start over when more than three minutes lay between two answers. On 2026-12-31 an update stopped the owner's daemon for 180 seconds, and with the checks before and after it a node that had been idle for 1 hour 33 minutes of its 2 hours began again. Now the gap is left out and what was seen before it counts. A turn that the node reports from the gap still starts the idle time over. If the node's daemon restarted in the same gap it forgot such a turn, and the node can go up to its idle time too early; unsaved work is copied also then, and a turn that still runs keeps it.
- **The node is held first**, as before every destruction. Then `cloud.salvage.create.request` packs everything into one archive, the owner reads it over the SSH access it has, and compares size and SHA-256. The hold ends by itself after two minutes, so the owner holds and asks again after the copy, and a session that changed since the start keeps the node.
- **The work itself is compared too.** A dev server, a script or somebody over SSH changes files without a session. The node says with the archive what state its unsaved work had before the packing began, a hash over the branches, the stashes and the files of each checkout, and of a folder that is no repository the size and time of each file. After the second hold the owner asks for the state again (`cloud.salvage.state.request`), and another one keeps the node until the next try. A node from before this answers without a state and is handled as before.
- **One packing at a time.** After a lost connection the owner may ask again while the first packing still runs, and both would write the same folder and the same refs. The second one is refused.
- **Work inside a submodule counts**, at any depth: commits that no remote has, stashes, and changes. It keeps a node from being destroyed without a copy, and such a checkout is copied as a whole folder.
- **Repositories in folders that Git ignores count too**, found by the same search as before the removal of a worktree (`NestedRepositories`). Each is a place of its own with its own bundle, so the checkout around it is not copied whole with its `node_modules`. The repository's own worktrees in such a folder are skipped, as they answer for themselves. When a folder cannot be searched, because it cannot be read or there are more than 250,000, nothing says what is missing and the copy fails.
- **A repository is a Git bundle**: all branches, and below `refs/kaji/salvage` each worktree's commit, its uncommitted and untracked files, what is staged, and every stash, without what a remote has. Files that Git ignores are left out, as they never counted as unsaved work.
- **What a bundle cannot hold is copied as whole folders**: LFS content, submodules, repositories inside a checkout, files that Git was told to skip, and folders that are no repository. If the folders do not have all of it either, because the object store lies elsewhere, packing fails.
- **In a folder that all users share, only the files of the daemon's user count.** A session that ran in `/tmp` makes it a folder without a repository, and systemd and snap keep folders there that only root may read. They made every copy fail: on 2026-12-31 this kept two nodes, `83ffa5a7f574` and `7b6490f62cb1`, after nine attempts. A shared folder is one with the sticky bit that everybody may write to, and only what lies right in it is looked at. In every other folder something unreadable may be work, so it still fails the copy. What the go command leaves there (`go-build…`, `go-link-…`) does not count either, as it can be made again: on 2027-01-01 it filled most of the 3.4 GB that were kept of one node. Nor do empty folders and the files that agents and the daemon keep there whenever they run (`.bun-…`, `adb.….log`, `kaji-mcp-….json`): looking at which agents are installed is enough to make some, so without this every node with a session in `/tmp` had unsaved work, and the copy had the session's token in it. The folder of Claude Code (`claude-…`) still counts, because sessions write drafts there.
- **A failure keeps the node.** The reason is in its detail, `cloud.step_failed` is sent once, and it is tried again after 30 minutes, then after 1, 2, 4 and at most 6 hours, since an attempt can move 8 GB. Another reason, a session that ran since and a restart of the owner's daemon start at 30 minutes again. A node whose daemon does not know the request yet fails in the same way until it is updated.
- **Archives are at most 8 GB** and are in `cloud-salvage` in the daemon's home, readable by its user only. The path is in the log and in `cloud.salvaged` of the `cloud.destroyed` event. Nothing deletes them.

## Alternatives considered

- **Take every read-only session or side chat for an inspection**: no label would be needed. The user may ask one about the code as the first work on a node, and the answer would be destroyed with the node within a minute.
- **Compare by merging into main, as `LandedIn` does**: it also finds squashed branches. It says nothing about commits that later ones took back, and cannot say yes once main went on in the same lines. A copy costs little now that it comes at the same time.

- **Count the gap as idle time when the node reports no turn**: the node would go sooner. Its daemon may have restarted and forgotten a turn, and after a night with the owner switched off each node would go at the first check.
- **A longer `staleCheck`**: one number. An update that takes longer, or a computer that sleeps, starts everything over again.

- **Push to a branch of the remote**: the work would be where the team looks for it, with no file to care for. A push publishes what nobody has looked at, uncommitted files with secrets included, and in a public repository to everyone. It also does nothing for folders without a remote, or when the node may not push.
- **Count nothing in `/tmp`, like the loose files of the home folder**: no copy would be needed at all. Sessions that start there put their results there, so it would lose work without a word.
- **Skip whatever cannot be read, in every folder**: shorter, but the copy would lack work of a project without anybody noticing.
- **Stop the machine instead of destroying it**: AWS and Google Cloud can, and nothing has to be copied. The disk of 100 GB goes on costing about 10 USD per month for each node, and the work stays out of reach until somebody starts it.
- **Destroy after a longer time without a copy**: simple, and most leftovers are worthless. The daemon cannot tell which are not.
- **Ask an agent on the node to commit and push**: it knows what the files are for. It costs tokens, can fail in many ways, and the machine runs on meanwhile.

## Consequences

- Unsaved work does not make an idle node cost more, as long as the copy succeeds. A session that waits for an answer ends with its node after a day, and its history with it.
- The copies use disk space on the owner's computer until someone deletes them.
- `kaji cloud destroy` without `--force` still refuses a node with unsaved work, and a node stopped for the budget keeps its work until it runs again.

## Verification

- `packages/daemon/fleet/cloud/salvage_test.go` covers the time limit, a damaged or partial copy, work that starts during the copy, a file that is saved during it, and the pauses between attempts.
- `packages/daemon/repo/git/salvage_test.go` restores a bundle into a fresh clone; `TestCloudSalvage` and `TestCloudSalvageFindsRepositoriesThatGitIgnores` in `packages/daemon/server` unpack what a real daemon packed.
- `packages/daemon/repo/git/patches_test.go` covers what counts as the same patch, and `TestCloudActivity` a commit that was cherry-picked into main.
- `TestCloudActivityCountsTurnsOnly` renames a session, runs an inspection and then a turn. `TestInspectionDoesNotKeepAnIdleNode` and `TestIdleNodeThatCannotBeDestroyedIsReported` cover the owner.
- `TestIdleTimeSurvivesAGap` covers an owner that is away for ten minutes, with and without a turn meanwhile.
- `TestCloudSalvageOfASharedFolder` packs a shared folder with an unreadable folder of another user, and checks that one of the user's own still fails.
- No run has used a real cloud account.
