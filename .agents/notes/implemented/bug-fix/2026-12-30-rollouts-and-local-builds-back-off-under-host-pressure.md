# Agent Note: Rollouts and local builds back off under host pressure

Status: implemented

## Problem

On a shared build host such as a 10-core Mac Studio, unthrottled rollouts and concurrent local builds/simulators saturated CPU, memory, and disk at the same time (1m load above 500 on 10 cores, `fseventsd` above 120% CPU and 34% RAM, 14 GiB free disk):

- `DefaultQuiet` was zero, so every merge in a burst triggered a fresh rollout build and full test suite immediately, and speculative pre-builds plus background release completion overlapped with active builds.
- `devrelease.Budget` only bounded RAM, not CPU load or thread fan-out: `check.go` ran up to `2*procs` concurrent test binaries each with `GOMAXPROCS=procs/2`, creating up to 100 Go threads plus spawned daemons and git subprocesses on a 10-core machine.
- Rollout builds, `xcodebuild` / iOS simulator test hosts (`YldmKeyboardTestHost`), and non-urgent local builds (`kaji daemon upgrade` / `devrelease.Store.Pack`) ran concurrently with no mutual exclusion or plain backpressure reason.
- Every rollout check cloned and deleted the repository tree into a fresh `.check-*` directory, archived workspaces were never unwatched from `workspaceWatcher`, FSEvents used a 50ms latency window, and daemon cache capping walked build caches every 5 seconds even under severe CPU pressure.

This extends [a rollout stays within its memory](2026-12-27-a-rollout-stays-within-its-memory.md), [a rollout waits for free disk space](2026-12-28-a-rollout-waits-for-free-disk-space.md), [a prepared build goes out first](2026-12-29-a-prepared-build-goes-out-first.md), [workspaces are watched with FSEvents on macOS](../architecture/2026-12-30-workspaces-are-watched-with-fsevents-on-macos.md), and [garbage collection](../feature/2026-12-26-garbage-collection.md).

## Decision

- **Coalesce rapid merges by default.** `rollout.DefaultQuiet` is 1 minute and `rollout.DefaultLimit` is 5 minutes so rapid merge bursts collapse into a single rollout build while continuous merges still ship within 5 minutes. Explicit `--quiet-period 0` and `kaji rollout now` / `Request` still build immediately.
- **Scale Go compile and test parallelism by host pressure.** `resources.BuildParallelism` caps parallelism smoothly from `maxProcs` down to `1` as 1m load per core or memory pressure rises; rollouts keep the minimum named below. `devrelease.BuildPlatforms`, `devrelease.Store.Pack` / `PackDaemon`, and `rollout.Source.check` all use pressure-capped parallelism. `check.go` caps test binary concurrency to `effectiveProcs` (not `2*procs`, and not less than half the processors) and bounds per-shard `GOMAXPROCS` to `1` (or `2` when `effectiveProcs >= 4`).
- **Serialize rollout builds with release completion and guard speculative pre-builds.** `Source.Build` and `Source.complete` serialize per rollout directory so background formal release completion never compiles beside the next rollout build, while preserving a formal release per shipped version. `Runner.CanPrepare` skips speculative `buildNext` pre-builds whenever host pressure is warning or severe or a simulator test is running.
- **A busy host holds a build back for ten minutes at most.** `Source.giveWay` lets a build start after `busyWait` although a simulator test runs or the pressure is severe, and the log says how long builds waited and for what. The time counts from the first wait since the last build started, for all commits together, and is kept in `<rollouts>/busy.json`: a wait per commit would begin anew with each merge, and one in memory with each restart. A disk without room is no matter of patience, so that wait has no end. Such a build uses `devrelease.MinBuildProcs` (2) processors at least, and its check runs half as many test programs at once as the host has processors.
- **What has begun does not give way.** Checks and the rest of a release wait for the disk only. The tests of a check are load themselves, and a check that stopped for them would hold itself up.
- **Prevent concurrent simulator tests and rollout builds.** `resources.RunningSimulatorTest` detects active `xcodebuild`, `xctest`, `*TestHost*` / `*Tests-Runner*`, and mutating `simctl` subcommands (ignoring read-only `simctl list`). Rollout `Room` / `waitToBuild` pause with a plain reason while simulator tests run or host pressure is severe. Active rollout builds write `<rollouts>/building.json` with their PID (stale markers from dead PIDs are cleaned up automatically); `server` refuses starting remote simulators (`On: true`) while a rollout build is running or host pressure is severe, while always allowing simulator shutdown (`On: false`).
- **Defer non-urgent local builds with a plain reason.** `devrelease.Store.Pack` and `PackDaemon` return `devrelease.DeferredError` when a rollout build is running, a simulator test is active, or host pressure is severe, unless `Store.Force` (`--force`) is set.
- **Surface plain waiting reasons.** `Pending.WaitReason` is persisted in `state.json`, logged once per kind of reason (the load in it differs at every look), and displayed by `kaji rollout status` (`Waiting: ...`).
- **Reduce filesystem and daemon churn.** `rollout.Source.check` reuses a persistent `<dir>/check-work/source` checkout reset with `git checkout --force --detach` + `git clean -fdx` (falling back to a fresh clone if corrupted), writes `.metadata_never_index` on macOS for rollout and temp build directories, raises FSEvents coalescing latency from `0.05`s to `0.25`s (still keeping `kFSEventStreamCreateFlagNoDefer` for instant first-event delivery), unwatches workspaces when archived if no other active workspace shares their directory, and backs off watcher safety rescans, degraded polling, merged-worktree retries, and non-low-disk cache capping during severe CPU/memory pressure.

## Alternatives considered

- **Keep `DefaultQuiet = 0` and only cap Go `-p`:** Rapid merges would still trigger back-to-back builds and test runs for intermediate commits that are already superseded, wasting host CPU and disk even at lower parallelism.
- **Block simulator tests using only a daemon-side lock:** Developer or CI `xcodebuild` / `YldmKeyboardTestHost` runs started outside Kaji's remote-simulator RPC would still collide with rollout builds. Process-table detection catches external Xcode/simulator runs while the `building.json` marker lets Kaji's own simulator RPC and local builds coordinate in the reverse direction.
- **Skip `Source.complete` for older versions under load:** That would break the invariant that every version rolled out to hosts gets a formal release. Serializing `Build` and `complete` with pressure-capped parallelism preserves every release without overlapping compiles.

- **Wait for an idle host without an end:** This was the first version. On the day it was merged, every look at the Mac Studio between 17:44 and 18:26 found a load of 315 to 755 on 10 cores, where severe begins at 30, and a dozen Xcode and simulator processes. 0.2.4.104 and 0.2.4.105 went out in that time from a service without the wait, and would not have with it.
- **Higher thresholds:** The load of that day was more than ten times the threshold, and simulator tests hold builds back whatever the load is. A threshold that lets such a day pass holds nothing back on any other.

## Consequences

- **Benefits:** Merge bursts produce one build instead of one per commit; rollout builds, simulator tests, and non-urgent local builds no longer pile onto an overloaded Mac Studio; filesystem churn from repeated check clones, Spotlight indexing, archived workspace watches, and 5-second cache walks drops sharply; operators see the exact reason a rollout or local build is waiting.
- **Costs:** On a host that is always busy, each build starts up to 10 minutes later than it could. A single isolated merge now waits up to 1 minute (`DefaultQuiet`) before building unless `--quiet-period 0` or `kaji rollout now` is used. Reusing `check-work/source` keeps one sparse checkout (~tens of MB) on disk inside the rollout directory between checks.

## Verification

- `packages/daemon/system/resources`: `TestAssessPressure`, `TestBuildParallelism`, `TestDetectSimulatorTest`.
- `packages/daemon/release/devrelease`: `TestRolloutBuildMarkerLifecycleAndStaleCleanup`, `TestAssessLocalBuildBackpressure`, `TestStorePackDefersUnlessForced`.
- `packages/daemon/release/rollout`: `TestWatchDefaultsCoalesceRapidMerges`, `TestRunnerSurfacesPlainWaitReasonAndSkipsPrepareUnderPressure`, `TestSourceBackpressureBlocksSimulatorAndSevereHostPressure`, `TestABusyHostHoldsBuildsBackOnlySoLong`, `TestACheckDoesNotWaitForABusyHost`, `TestCheckReusesPersistentCheckoutAcrossCommits`, plus existing rollout/source/events tests.
- `packages/daemon/server`: `TestRemoteSimulatorStartBlockedDuringActiveRolloutBuild`, `TestWorkspaceWatcherUnwatchOnArchive`, `TestWorkspaceWatcherUnwatchReleasesDirectories`.
- `apps/cli/internal/daemoncmd`: `TestRolloutWatchDefaultsAndFlagValidation`, `TestRolloutAppliesABuild`.
