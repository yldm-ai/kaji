# Agent Note: A rollout waits for free disk space

Status: implemented

## Problem

A build of all platforms and its checks need a few gigabytes for a while. When the computer that rolls out also compiles other things, its disk can run short at the same time. A build then fails for a reason that has nothing to do with the commit, and by then it has taken the last space from everybody else on that computer.

## Decision

- **A build, its checks and the extra platforms of a release start only when the disk has 12 GB free.** `--min-free` of `kaji rollout watch` and `kaji rollout now` sets another number of GB, and 0 never waits.
- **Below that the rollout waits.** It looks again every 30 seconds, says once that it waits and once when there is room again. The commit is not marked as failed, and stopping the service ends the wait.
- **Only the next build waits, and the watch goes on.** Hosts that were busy or out of reach still get the last build, `kaji rollout now` and later merges are noticed, and what is built once there is room is the newest commit.
- **A build that exists already is handed out without looking at the disk**, since that needs no room to speak of.
- **When the free space cannot be read, nothing waits.**

## Alternatives considered

- **Clean the Go cache from here**: other builds on the same computer use it as well, and an entry that looks unused for an hour may be in use by a running build.
- **Keep the linked test programs out of the Go cache**: there is nothing to keep out. `go test -c` of Go 1.27 does not put the linked program there; only `go run` and `go tool` do. With empty caches of their own, the same packages took 81 MB with and without `-c`.
- **Fail the commit and try again later**: a failed commit is not built again before the next merge.

## Consequences

- On a disk that stays full, no new version goes out until somebody makes room. The log says so, and `kaji rollout status` names the disk when a release waits for its other platforms.
- The limit is looked at before the work begins. Something else can still fill the disk while a build runs.
- `.check-*` folders of a program that was stopped need nothing new: every start of `kaji rollout watch` or `now` removes them already (`Source.Sweep`).

## Verification

- `TestAShortDiskHoldsOnlyTheNextBuildBack` has a host take the last build, a later merge and a request while the disk is short.
- `TestBuildWaitsForFreeSpace` lets the free space rise past the limit, counts what is logged, and covers a disk that cannot be asked, a build that exists already and a service that is stopped while it waits.
- `TestRolloutWatchDefaultsAndFlagValidation` covers the default and a negative number.
