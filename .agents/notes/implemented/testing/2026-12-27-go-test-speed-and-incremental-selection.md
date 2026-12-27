# Agent Note: Go test profiling, affected-only selection, shared worktree cache, and parallel caps

Status: implemented

## Problem

Running Go tests across Kaji's `go.work` monorepo was slow both locally and across git worktrees:

- `make test` invoked `go test` seven times sequentially, once per module, without `-trimpath` or concurrency caps.
- Without `-trimpath`, Go embeds each worktree's absolute directory path into compiler build IDs. Every new git worktree missed both the build cache and the test result cache for workspace packages (227.38s to recompile a 9-package subset in a second worktree).
- There was no incremental test selector to run only packages affected by branch or working-tree changes, nor a built-in profiler for ranking slow packages and tests.
- Uncapped concurrency in `devrelease.Store.PackDaemon` could OOM-kill `go build` when run beside other test packages (`TestPackAndProbeDaemon` failed with `signal: killed` at 481.30s on a 4-core/15 GiB Linux host).
- Several backend test packages spent most of their time waiting sequentially or running production-strength scrypt KDF rounds: `packages/daemon/datafile` ran `age` scrypt at work factor 18 across 10 sequential tests (38.45s warm, 110.53s under load), and isolated slow tests in `plugins`, `mcp`, `schedule`, `agentworker`, `providers`, `session`, and `git` lacked `t.Parallel()`.

## Decision

- **Shared Go test runner (`.github/scripts/gotest/`)**: A zero-dependency pure-Go helper module drives `make test`, `make test-backend`, `make test-affected`, `make test-profile`, and the CI `backend` job. Keeping it in its own `go.mod` invoked with `GOWORK=off go -C .github/scripts/gotest run -trimpath .` keeps shipped binaries untouched and avoids modifying root `go.work`.
- **Cross-worktree build and test cache sharing**: Every `go test`, `go vet`, and `make cli` invocation passes `-trimpath`. `gotest` resolves a host-level `GOCACHE` outside the worktree (never worktree-local), exports `GOMODCACHE`/`GOPATH`/`GOENV`, drops unreadable `GOTMPDIR` values, and for `--scope backend` generates a temporary `go.work` excluding `./apps/kaji` when `GOWORK` is unset so public backend tests work without private desktop module credentials.
- **Incremental / affected-only test selection (`make test-affected`)**: `SelectAffected` collects committed branch changes against `merge-base(TEST_BASE, HEAD)` plus staged, unstaged, and untracked files, builds the reverse dependency graph across `Imports`, `TestImports`, and `XTestImports` from `go list -json`, and computes the transitive closure of affected packages.
  - Changes strictly to `*_test.go` files seed only their own package because Go never compiles another package's tests as an import.
  - Non-test files inside a package directory (including `testdata/` and embedded assets) and module `go.mod`/`go.sum` edits propagate through all transitive reverse importers.
  - `.github/scripts/*` (outside `.github/scripts/gotest/`) and `apps/kaji/nsgo.yaml` seed `packages/daemon/devrelease` and `packages/daemon/rollout`. `go.work`/`go.work.sum` select all packages in scope; docs, notes, and `apps/site/` select none.
- **CPU and memory-aware parallel caps**: `ComputeCaps` bounds `-p` by `min(GOMAXPROCS, 8, availMemBytes / 2 GiB)` (reading `/proc/meminfo` and Linux cgroup v2 `memory.high`/`memory.max` excluding reclaimable file cache) and caps `-parallel` at `min(GOMAXPROCS, 4)`, with `GO_TEST_P` and `GO_TEST_PARALLEL` overrides. `devrelease.Store.PackDaemon` now acquires `SharedBudget` (`linkMemory`), caps `-p` to `max(1, GOMAXPROCS/2)`, and places `TMPDIR`/`GOTMPDIR` on disk inside its temporary directory.
- **Slow package optimizations**:
  - `packages/daemon/datafile` exposes an unexported `scryptWorkFactor` (0 in production, preserving `age`'s default work factor 18); `TestMain` asserts the default is 0 before setting 10 for tests, and all 10 tests run with `t.Parallel()`.
  - Isolated slow tests without environment, working-directory, or package-global mutations call `t.Parallel()` across `providers`, `plugins`, `mcp`, `schedule`, `agentworker`, `session`, and `git`, while `TestStoppedOneShotTurnStopsTheAgentBehindItsLauncher` runs its three launcher checks concurrently within the test.
  - `packages/daemon/rollout`'s `TestSignedIndexIsAccepted` passes `-trimpath` when building `github.com/nsgo-dev/nsgo/cmd/nsgo`.

## Alternatives considered

- **Adding affected-only selection to `packages/daemon/rollout/check.go`**: Rejected. [2026-12-26-a-rollout-builds-and-tests-at-the-same-time](../feature/2026-12-26-a-rollout-builds-and-tests-at-the-same-time.md) intentionally keeps release rollouts testing all backend packages without cached test results whenever backend-reachable files change. Affected-only selection belongs in developer and inner-loop workflows (`make test-affected`), not release gating.
- **A Bash + Python test selector script**: Rejected. Go is guaranteed on every developer and CI machine, parses `go list -json` and `go test -json` natively with stdlib `encoding/json`, avoids Python/jq version drift across macOS and Linux, and has fast unit tests (`make test-gotest`).
- **Adding `t.Parallel()` to `packages/daemon/server` and `apps/cli`**: Deferred. Those packages have 92 and 151 environment/directory mutations respectively; parallelizing them safely requires deeper refactoring of test helpers, whereas the 8 optimized packages yielded a 3.15x wall-clock speedup with minimal diff risk.

## Consequences

- Cross-worktree test compilation on a 9-package subset drops from 227.38s to 3.89s (58.5x faster), and unchanged packages hit Go's `(cached)` test result cache across worktrees.
- Across the 8 optimized slow packages (1,262 tests), uncached wall-clock time drops from 493.16s sequential to 156.55s at `-p=4 -parallel=4` (3.15x faster; 173.11s at `-p=2 -parallel=4`), and `packages/daemon/devrelease` passes in 38.87s instead of being OOM-killed at 483.04s.
- Docs-only or single-package test edits run in seconds via `make test-affected` instead of running the full backend suite.
- Any new non-Go file outside a module read by backend tests must be added to `SelectAffected` in `.github/scripts/gotest/affected.go` so `make test-affected` does not miss it.
- CI's `workflows` job runs `make test-gotest` (via `GOWORK=off go -C .github/scripts/gotest test -trimpath ./...`), and the `backend` job prints a ranked slow-package/slow-test profile summary on every run.

## Verification

- `make test-gotest` covers cap computation, Linux `/proc/meminfo` and cgroup v2 parsing, reverse-dependency and test-only affected selection, shared `GOCACHE` resolution, flag construction, and `go test -json` profiling.
- All 8 optimized packages plus `packages/daemon/devrelease` and `packages/daemon/rollout` pass with `-count=1 -trimpath` under `-p=4 -parallel=4` and `-p=2 -parallel=4`.
- `actionlint` passes on `.github/workflows/ci.yml` and `go vet -trimpath` passes across all modified packages.
