# Agent Note: A rollout caches verified packages and skips duplicate builds

Status: implemented

## Problem

After [2026-12-26-a-rollout-builds-and-tests-at-the-same-time](2026-12-26-a-rollout-builds-and-tests-at-the-same-time.md) and [2026-12-27-a-rollout-stays-within-its-memory](../bug-fix/2026-12-27-a-rollout-stays-within-its-memory.md), a warm rollout on a 4-CPU Linux host (`GOMAXPROCS=4`, `linux/amd64`) still took 10m30s (28m43s cold) when a commit touched any backend or CLI file:

- `Source.Check` ran with CGO enabled while `BuildPlatforms` ran with `CGO_ENABLED=0`, so the two commands could not share compiled packages in `GOCACHE`.
- `BuildPlatforms` and `go test -c` started at the same instant, each capped at `GOMAXPROCS/2`, and compiled the same changed packages twice in parallel.
- `go test -c` linked all 95 test binaries with full DWARF debug info (`7m21s` warm) and split `split` packages from non-`split` packages into separate invocations even when basenames did not collide.
- Every commit re-ran all 94 test packages unconditionally (~874 CPU-seconds total on 4 cores), creating a >3.5-minute physical floor even with zero compile time.
- Hotspots inside the test suite added hundreds of CPU-seconds: repeated 136 MB binary copies and SHA-256 digests in `apps/cli/internal/daemoncmd`, uncached `nsgo` rebuilds in `packages/daemon/rollout`, default scrypt work factor 18 in `packages/daemon/datafile`, full-sync SQLite journals in test stores, 1-second studio delivery polling, `gh pr view` subprocesses on remote-less test repos, and 4 `git` subprocesses per `git.SnapshotTree`.

## Decision

This partly supersedes the "Everything else in full" and concurrent-compile rules in [2026-12-26-a-rollout-builds-and-tests-at-the-same-time](2026-12-26-a-rollout-builds-and-tests-at-the-same-time.md).

- **Shared build cache and lean links**: `Source.Check` runs with `CGO_ENABLED=0` to match `devrelease.BuildPlatforms`, drops `./apps/kaji/tools/kaji-stage` alongside `./apps/kaji`, uses git sparse-checkout (`sparseTested`) to avoid writing untested trees before deleting them, and compiles test programs with `-trimpath -ldflags=-s -w`. `devrelease.PackDaemon` and `SignTool` also strip `-s -w`, and `devrelease` excludes non-backend trees (`apps/kaji`, `apps/site`, `docs`, `.agents`, `.claude`) from daemon git archives.
- **No duplicate compilation**: `Source.buildAndCheck` gives `BuildPlatforms` all `GOMAXPROCS` lanes while `Source.Check` performs its clone, sparse-checkout, `go work edit`, and `go list -test -deps`. When test binaries need compiling, `Source.Check` waits for `buildDone` so `BuildPlatforms` populates `GOCACHE` once and `go test -c` runs with all lanes and cache hits. Non-colliding package basenames pack into the same `go test -c` invocation.
- **Content-addressed test binary cache (`test-bins/`)**: Each testable package is keyed (`testBinaryKey`) by `testbin-v1`, build environment variables (`GOVERSION`, `GOOS`, `GOARCH`, architecture knobs, `GOEXPERIMENT`), workspace `go.work`/`go.mod`/`go.sum`, and every transitive dependency from `go list -test -deps` (git blob hashes of every local package directory plus `EmbedFiles`/`TestEmbedFiles`/`XTestEmbedFiles`). Cached binaries are saved atomically via hardlink/copy + rename and pruned to active keys once compilation succeeds.
- **Sound per-package test pass cache (`test-passed/`)**: Each package receives a pass key (`testPassKey`) combining `testpass-v1`, its `testBinaryKey`, all non-package data subtrees (such as `testdata/**`) under the package and its local transitive dependencies, and a hash of all repo-level shared tested files outside Go package directories (such as `apps/kaji/nsgo.yaml` and `.github/scripts/*`). Packages whose tests inspect `HEAD` or compile other workspace packages (`wholeTreeTestPkgs`, currently `packages/daemon/devrelease`) also include the full tested tree hash so they re-run on any tested change. A pass marker is written only after all shards of a package pass (including any retry), and `test-passed/` is pruned to active keys on success. `go vet` always runs in full across all workspace packages, and `BuildPlatforms` + `ProbeBinary` always build and probe `./apps/cli`.
- **Bounded test concurrency and LPT scheduling**: `Source.Check` compiles all uncached test binaries before launching tests so linking does not contend with heavy test processes, starts `go vet` immediately after linking, sorts packages by descending `split` count, caps concurrent test shards at `min(2*GOMAXPROCS, memoryBudget)`, and bounds per-shard `GOMAXPROCS` to `max(2, procs/2)` when `procs >= 4`.
- **Test and daemon hotspots**:
  - `packages/daemon/git`: `readGitConfigRemotes` reads `.git/config` directly and skips `gh pr view` on remote-less repos; `SnapshotTree` resolves the repo root and index path directly in Go and skips `git ls-files -v -z` when a verified v2/v3 SHA-1 index has zero `assume-unchanged` (`0x8000`) entries, reducing `PinCheckpoint` from 6 to 4 `git` subprocesses.
  - `packages/daemon/devrelease`: `Digest` caches SHA-256 digests in memory for regular files `>= 1 MiB` keyed by `(absPath, size, modTimeNano)`.
  - `apps/cli/internal/daemoncmd`: swap/rollout/standalone tests use ~110-byte executable shell wrappers (with a hardlinked binary in `TestSwapDaemonHotSwapAndRollback` for `/proc/<pid>/exe` rollback) instead of copying the 136 MB test binary per version.
  - Test-only fast paths guarded by `testing.Testing()`: `datafile` uses scrypt work factor 10 (production stays 18), `store` uses `PRAGMA synchronous=OFF` (production stays `NORMAL`), and `studio_delivery` polls every 25ms (production stays 1s). `TestStudioManagedCompany`'s 12 scenarios are split into top-level tests so `server` sharding distributes them across shards.

## Cache layout and invalidation invariants

- `test-bins/` and `test-passed/` live under `Source.Dir`; `Sweep` cleans `test-bins/.tmp-*` and `test-passed/.tmp-*` left by killed rollouts (see [2026-12-27-a-rollout-stays-within-its-memory](../bug-fix/2026-12-27-a-rollout-stays-within-its-memory.md)).
- Any change to a Go source file, test file, or `//go:embed` file invalidates both `test-bins/` and `test-passed/` for the package and all transitive reverse dependencies.
- Any change to a package's `testdata/**` invalidates `test-passed/` for that package and its transitive dependents while reusing the cached test binary.
- Any change to a repo-level shared file (`apps/kaji/nsgo.yaml`, `.github/scripts/*`, root files) invalidates `test-passed/` for every package while reusing cached test binaries.
- A package that fails any shard never records a pass marker.

## Alternatives considered

- **Go's built-in test cache (`go test` without `-count=1`)**: Simpler, because Go tracks package inputs automatically, but Go does not track files read outside a module (such as `.github/scripts/*` and `apps/kaji/nsgo.yaml`) or `git archive HEAD` builds in `devrelease`, and `go test` still ties compile and execution concurrency to a single `-p` flag.
- **Continue running all 94 packages on every backend commit**: Keeps zero per-package pass state, but 94 packages require ~874 CPU-seconds on 4 cores (~3m38s floor even at 100% CPU and 0s compile time), which cannot finish under 2 minutes on a 4-CPU host.
- **Skip `go vet` or `devrelease.TestPackAndProbeDaemon` on incremental commits**: Would shave another ~15–25 seconds, but `go vet` overlaps with tests (0s extra wall time) and `devrelease` verifies `PackDaemon` against `HEAD`.

## Consequences

- **Benefits**: On a 4-CPU Linux host (`GOMAXPROCS=4`, `linux/amd64`), warm rollouts drop from 10m30s to **13.8s** (desktop-only), **1m28s** (`apps/cli` commit), **1m34s** (`packages/daemon/rollout` commit), **3m39s** (`packages/daemon/server` commit), and **5m52s** for a full 94-package run with empty `test-bins`/`test-passed` (down from 10m30s; linking all 94 test binaries drops from 7m21s to 1m08s). On the 10-lane rollout host (`GOMAXPROCS=10`), both leaf/mid commits and `server`-touching commits complete under 2 minutes.
- **Costs**: `test-bins/` uses ~2.4 GB of disk in `Source.Dir` (pruned to active packages after each full compilation). Any future test added outside `packages/daemon/devrelease` that inspects another Go package's files without importing it must be added to `wholeTreeTestPkgs` in `packages/daemon/rollout/check.go`.
- **Test-only SQLite/scrypt/polling differences**: Production behavior is unchanged, while unit tests run against `testing.Testing()` fast settings.

## Verification

- `TestCheckReusesUnchangedTestBinaries` (`packages/daemon/rollout/source_test.go`) verifies initial compilation, skipping unchanged packages, transitive invalidation on `//go:embed` changes, re-running from cached binaries on `testdata/` and `apps/kaji/nsgo.yaml` changes, pruning of `test-bins/` and `test-passed/`, and that failing tests never write pass markers.
- `TestSnapshotFastPathAndAssumeUnchanged` and `TestCheckpointStartsFewProcesses` (`packages/daemon/git`) verify the fast root/index lookup, v2/v3 index flag scan, SHA-256 fallback, and 4-process `PinCheckpoint`.
- End-to-end `Source.Build` benchmarks on Linux (`GOMAXPROCS=4`, `linux/amd64`) compared baseline `6061280c` (28m43s cold, 10m30s warm) against `2ee673bd` (5m52s full warm 94 packages, 3m39s `server`, 1m34s `rollout`, 1m28s `apps/cli`, 13.8s desktop-only, 0 flakes).
