# Agent Note: A rollout stays within its memory

Status: implemented

## Problem

A computer that runs `kaji rollout watch` beside virtual machines ran out of memory, and the kernel killed another program. The rollout used 19 to 20 GB at that moment:

- `devrelease.Lanes` gave each caller half of the memory that was available at that moment. The builds for the platforms, the linking of the test programs, the tests and vet each decided for themselves, so together they took far more. The number of tests did not depend on the memory at all.
- Nothing looked again later. A virtual machine that was given its memory, but had not used it yet, was invisible.
- The go command wrote its temporary files to `/tmp`, which is in memory on many Linux systems. At least 2 GB were such files.
- `Lanes` did not see the limits of a service, such as `MemoryHigh=8G` and `MemoryMax=14G`. A command that the kernel kills at the limit would have failed the rollout, and a failed one waits for the next merge.

## Decision

- **One budget**: `devrelease.Budget` replaces `Lanes`. The builds for the platforms, the linking, every test program, vet and the rest of a release that is built later (`Source.complete`) each take what they are expected to need before they start, and give it back afterwards. All rollouts of a process share `SharedBudget`. The tests get no more than half of it, so that the last programs can be compiled while the first ones run.
- **What the budget is**: the smaller of half of the memory that the computer has available, and what `memory.high` and `memory.max` of the own cgroup and of all above it leave. The cache of files on a disk does not count as used there, because the kernel takes it back; files in a tmpfs do.
- **It is read again** before each command. While others on the computer use the memory, new commands wait. One of them always runs, so a rollout becomes slow and never stands still.
- **Temporary files on the disk**: `TMPDIR` and `GOTMPDIR` of the go commands and of the tests are in the directory of the rollout, in `.check-*/t` and in `builds/*/.temp-*`. They go with the check and the build. `rollout.Sweep` removes what a killed rollout left (including `test-bins/.tmp-*` and `test-passed/.tmp-*` from [2026-12-27-a-rollout-caches-verified-packages-and-skips-duplicate-builds](../feature/2026-12-27-a-rollout-caches-verified-packages-and-skips-duplicate-builds.md)), when the next one starts and holds the lock.
- **Short paths for sockets**: the tests put sockets below `TMPDIR`. When its path has more than 50 characters, which it has not with the usual directory of a rollout, `TMPDIR` is a link to it in `/tmp`.
- **A killed command is no verdict**: when the error of a build or check has `signal: killed`, `Source.onceMore` runs both once more with one command at a time. Only then the rollout fails. A build that fails because an entry of the Go cache went away is repeated in the same way, with as many commands as before.

## Alternatives considered

- **A library for the limits**: `github.com/KimMachineGun/automemlimit` is maintained and reads the cgroup files, but only `memory.max`, and not what is in use. The kernel slows everything down above `memory.high`, so that limit matters first.
- **All of the available memory instead of half**: a rollout is rarely alone on its computer, and what others were promised but do not use yet looks available.
- **`semaphore.Weighted` of `golang.org/x/sync`**: its size is fixed, while this budget follows the system.
- **Only the limits of the service**: the kernel then decides which command ends, and no other computer would be protected.

## Consequences

- With little memory a rollout takes longer.
- What a command needs is an estimate in `check.go` and `platforms.go`. When a program outgrows it, the budget is wrong by the difference.
- A commit whose own test prints `signal: killed` and fails is checked twice.
- systemd stops a whole service by default when the kernel kills one of its processes. The second run needs `OOMPolicy=continue` in the unit. Without it, the restarted watch builds the commit again, because it is still pending.
- The disk of the rollout needs room for the temporary files, a few gigabytes.

## Verification

`TestCgroupRoom` reads fake limits, `TestBudgetIsShared`, `TestBudgetWaitsForMemory` and `TestSingleLane` cover the budget, `TestKilledCheckRunsOnceMore` a test program that is killed, and `TestSweepRemovesWhatAKilledRolloutLeft` the files. A real build with its check on Linux with 4 processors, `MemoryHigh=8G` and `MemoryMax=10G` had a peak of 3.8 GB in use without file cache, before this change 5.8 GB. It took 468 s, of which 65 s repeated a flaky test, and 375 s without limits.
