# Agent Note: Quiet workspaces are not read again

Status: implemented

## Problem

With FSEvents a Mac no longer polls its workspaces, but a daemon with 72 of them still used a quarter of a processor while nothing happened. More than nine tenths of that was system time for starting git. Two things started it: the safety rescan read every healthy workspace again each 30 seconds, and every list of the workspaces, which the apps ask of each computer every few seconds, read all of them again, although the watcher had just read them.

## Decision

- The watcher keeps what its last read of a root found and when that read began. A list takes this status as long as nothing changed since (`workspaceWatcher.Unchanged`): the watches are healthy, no event waits, no read runs, the last one succeeded with the same base, and `HEAD`, `index` and `logs/HEAD` are older than it. Only what changes elsewhere is brought up to date then, such as the pull request (`git.RenewStatus`).
- Where the system watches whole trees, the safety rescan of a healthy root comes every two minutes (`watchTreeRescan`) instead of every 30 seconds.
- The watcher also watches `refs/remotes` and `reftable`, so a push or a fetch is a change like any other and does not wait for the rescan. Folders below `refs` are watched even when a branch is called `build` or `dist`.
- The address of origin that git resolved is reused for ten minutes while the configuration of the repository is the same (`git.knownRemoteURL`). The watcher's reads and the lists use it, a status that a client asks for by itself does not.

## Alternatives considered

- **Longer intervals between the lists of the apps**: they are what shows the sessions and workspaces of the other computers, and would show them late.
- **No safety rescan with FSEvents**: the system reports most of what it drops, but not what happens while a volume is away or its service is slow.
- **The address of origin read from the configuration file**: `url.<base>.insteadOf` can also be in the configuration of the user or the computer, and only git puts these together.
- **The same for watches that open files**: a repository can have thousands of remote branches, each a file to open. These computers keep their 30 seconds and read the workspaces for a list as before.

## Consequences

- A file that was written within the moment that an event takes to arrive may be missing in a list, and is in the next one. A commit is not, because of the three files that are looked at.
- An address of origin that the user changes in the configuration of the computer shows up to ten minutes later.
- An event that the system loses without saying so shows within two minutes instead of 30 seconds.

## Verification

- `TestListOfUnchangedWorkspacesStartsNoGit`, `TestWatcherSeesRemoteBranchesMove`, `TestSlowReadsAreMadeLessOften`, `TestWatchedStatusReusesTheAddressOfOrigin`
