# Agent Note: The daemon collects its own garbage

Status: implemented

## Problem

A Mac that ran sessions around the clock was down to 1.8 GB of free disk space. 28 daemon builds took 3.7 GB, because `PruneVersions` kept every build for a day and a rollout installs one per merge. Worktrees took 12 GB. Build caches grow back after they are emptied by hand, since Go only drops entries that were unused for five days. Automatic placement passes over a host with less than 10 GB, so the computer stopped getting work until somebody cleaned up.

## Decision

The daemon that serves a home collects every 6 hours, at once when a disk it uses has less than 15 GB free, and when `kaji gc` asks. `server/gc.go` holds the schedule, the report and the record in `gc.json`; package `gc` handles caches and temporary files. The `gc` section of `config.yaml` has the thresholds.

- **Upkeep**: daemon builds and build caches are looked at every 30 minutes, and 5 minutes after a daemon of another version took over. With a rollout every 17 minutes, 18 old builds and 280 GB of Go cache came together on one host within the 6 hours between two collections. While a disk is low it is every 10 minutes, because builds filled a Mac with 25 GB within half an hour. Upkeep never looks at worktrees or temporary files: judging a worktree runs git and lists processes, and those of merged pull requests have their own retry.
- **An interrupted collection does not count**: an update stops the collection of the daemon it replaces. That one was recorded as done, so the next daemon waited 6 hours, and a host was left with 24 builds and 240 GB of cache. `gc.json` now only takes the time of a collection that was completed; what an interrupted one freed is still counted.
- **Daemon builds**: `devrelease.PruneVersions` keeps the selected build and the one before it (the newest two when none is selected), what the `kaji` link names and what a process runs from. A build is safe for an hour after its installation, but only for ten minutes when the selected build was installed after it, because updates do not go back to it. Only the newest is safe for a day, because a busy daemon may still have to switch to it.
- **Worktrees**: the evaluation of workspace cleanup decides, in a mode of its own (`cleanupMode.gc`) that matches archived workspaces and those whose pull request was merged, which [another note](2026-12-27-a-merge-removes-the-worktree.md) covers. Every protection applies: uncommitted and unpushed work, files that exist only there, nested repositories, running sessions, pins and projects with cleanup off. Garbage collection never forces. On a low disk an archived worktree waits for an hour instead of `archived_worktree_days`, because a cloud node does not live for seven days. The protections are the same, and 0 days still keep all.
- **Build caches**: `gc.PruneCache` removes the least recently used entries of the Go cache and of golangci-lint's, which has the same layout. The Go cache is where `GOCACHE` or `go env` says, or Go's own settings file when the daemon does not find the go command, and also at the default place, where a cache stays behind when `GOCACHE` moves it, for example to a directory for all checkouts of a build machine. It only touches files named like cache entries. A cache is also held below a quarter of its disk, as 20 GB are half of the disk of a small node. Entries that look younger than two hours stay while a build runs, on a low disk too: Go refreshes the time of an entry at most hourly, so one that was read a moment ago can look an hour old, and a long build reads it again later. Four hours were tried first and left 47 of 86 GB in the cache of a busy Mac. Shorter graces of 90 minutes, and 30 on a low disk, freed more, but took the standard library from a release on 2026-12-28 while it compiled. Entries that another user owns, such as after `sudo go build`, are passed over without an error, as they would be reported for ever.
- **A low disk without a build**: when no program that reads these caches runs (`gc.Building`), nothing can be about to read an older entry, so only the last 10 minutes stay. The question is asked again every quarter second while such entries go, and a build that started ends it. A build that starts within that quarter second can still miss an entry it has just looked up, and works when it is run again. Without this a node whose cache was all from the last two hours had 0 to 8 GB free, and a collection freed 176 MB.
- **Temporary files**: a list of names that one operation creates and removes itself, so an old one was left by a killed process. Files that a session, a worker or a user may still need, such as `kaji-mcp-*` and `kaji-demo-*`, are deliberately not on it.
- **Low disk**: the threshold is above the one of placement, so that space is freed before the host loses work. Caches come last and give up only what is missing to one and a half times the threshold, and never an entry that a build may be using. A cache that was all used within two hours frees nothing while builds run: a collection on a Mac with 14 GB left once freed 0.5 GB and none of its 78 GB of cache. The report says how much is missing. A disk that stays low is tried again every 30 minutes. The disks of the caches found by the last collection count too, because a cache can be a link to another disk.
- **Reporting**: the daemon status, `kaji control status` and the event `host.gc` carry the last collection that freed something. A collection that found nothing is no event.
- **Only a serving process collects by itself**: `server.Start` does not, `StartGC` does. Tests and embedded daemons would otherwise empty the caches of the computer they run on. That did not cover a test that starts the whole `kaji daemon run`, so in a test binary the real caches and the real temporary directory are out of reach as well, which [another note](../process/2026-12-29-what-a-test-starts-ends-with-it.md) covers.
- **Settings are local**: `gc` is `json:"-"` like `event_webhook`, so no client can make a daemon delete more, and an older app that saves the settings does not reset it.

## Alternatives considered

- **Switch on the inactivity rule of workspace cleanup by default**: it needs no new rule. It also acts on workspaces that are not archived, and it is off because deleting those is the user's choice. An archived workspace was put away already.
- **`go clean -cache` when the cache is too large**: one line, and Go's own. It throws away what the next build needs, so every session on the host starts cold at the moment the disk is short.
- **Rely on Go's own trim**: it needs no code. It has no size limit, only its fixed five days, within which the cache reached 80 GB on this computer.
- **Remove `go/pkg/mod` as well**: it is large too. It holds sources that debuggers and editors have open, and its files only come back with network access.
- **Keep the pruning loop of the CLI beside the new one**: a smaller change. Two owners of one directory would have different grace periods, and what the old one freed would be in no report.
- **A table in the database for the record**: it is where cleanup receipts are. The status needs one record only, and a file needs no migration.
- **A shorter `gc.interval_hours` instead of upkeep**: no second schedule. It would judge every archived worktree as often, and a host with its own interval would keep the problem.
- **A shorter grace**: it would hold the limit on every host and free more on a low disk. An entry of an hour can be in use right now, so builds fail on the hosts that build the most, with an error that looks like one of the code.
- **Remove the worktrees of finished sessions that nobody archived, on a low disk**: they are most of what a busy node holds. A session that is done is often asked for one more change, and its pull request is still open.
- **Pruning when a rollout selects a build**: at the earliest moment. The worker processes of the replaced daemon still run from the old build then, and the daemon would no longer be the only owner of that directory.

## Consequences

- A host settles at two builds, plus one that waits and those that a worker still runs from, and about 20 GB per cache plus what its builds used within the last hour and a half, without anyone looking.
- A worktree that nobody archived and whose work was not merged stays, however old; for those there is the inactivity rule of workspace cleanup.
- After a low disk the first builds are slower.
- A cache stays above its limit when more than that was used within two hours: 78 of 84 GB on the busiest host, as measured. The report says by how much.
- A build that runs for more than half an hour can lose an entry it still needs and fail; running it again builds the entry anew.
- The freed bytes are the sizes of the files. Snapshots and clones of the file system can keep space in use, so the report also has the free space before and after.
- With `gc.auto` off, old daemon builds stay as well, which were removed hourly before.
- On a computer with several daemons, each one prunes the shared caches by its own limit, so the smallest one counts.

## Verification

`TestPruneVersionsOfABusyDay` has 28 builds of one day, `TestPruneVersionsOlderThanTheSelectedOne` those of one hour. `TestInterruptedGarbageCollectionStaysDue` cancels collections, and `TestGarbageCollectionUpkeep*` cover the shorter schedule, and that upkeep leaves worktrees alone. `TestPruneCacheGrace` has entries of all ages with and without a low disk, `TestPruneCacheOnALowDiskWithoutABuild` and `TestPruneCacheStopsForABuild` those that go while nothing builds. `TestArchivedWorktreesGoOnALowDisk` covers the shorter wait. `TestBuildCachesWithoutTheGoCommand` moves the cache. `TestGarbageCollection` runs a dry run and a collection over every kind, with worktrees that are clean, dirty, unpushed, recent, not archived or hold an ignored file. `TestGarbageCollectionOnALowDisk` lowers the free space. `TestPruneCache*` and `TestPruneTemp` cover what is not theirs to remove. `TestCLIGC` runs the command. A nearly full disk was only simulated.
