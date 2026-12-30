# Agent Note: A build is proven on one computer first

Status: implemented

## Problem

The checks of a release and the way it reaches the computers became much faster (#1355, #1366, #1371, #1373). Compared with the code before, a build could go out that was held back earlier:

- **The first computer proved nothing when it was busy, turned off or took no builds.** All others then got the build at the same moment. Before, at most four got it at a time.
- **A service that started again while the first computer was watched took the running build for a proven one**, because the computer answered that it runs the build already. This was so before as well, and its effect grew with the size of the group that follows.
- **A package whose tests failed once and passed on the repeat was remembered as passed.** The next commits skipped it, where the old code ran it again. A commit that makes a test fail now and then was noticed at most once.
- **Changed `GOFLAGS`, such as build tags, did not run unchanged packages again.** The old code ran every test for every commit with other files.

One fault held good commits back: the cache of test programs was trimmed before the repeats, so a program that had to run once more could be gone.

## Decision

- **The build goes to one computer after the other until one has run it and passed the watch, and then to all others at once.** One that is busy, out of reach, takes no builds or runs something newer makes room for the next. When none can prove the build and one is waiting, the rollout waits and says so once in the log.
- **`state.json` keeps the computer that is watched and the version** (`rollout.trial`). After a restart that computer comes first and is watched to the end, by `kaji rollout apply --watch`, although it runs the build already. A state without the entry proves nothing, so the build is watched once more.
- **Only a package that passed at once is remembered.**
- **`GOFLAGS` belongs to the key of a test program**, and by that to the key of a passed package.
- **The cache is trimmed after the repeats.**

## Rule for tests that read other packages

A package is skipped when nothing in its key changed. The key covers the packages that it imports, also those that only its tests import, with every file in their folders and in those below them that hold no package, and all files that belong to no package, such as `.github/scripts` and `apps/ade/nsgo.yaml`. A test that reads or compiles files of a package that it does not import has to name its own package in `wholeTreeTestPkgs` (`packages/daemon/release/rollout/check.go`), as `devrelease` does. On 2026-12-28 no other test needs it.

Which folders hold a package, and which of these have tests, is in every key. A test of the layout, such as `packages/daemon/layout_test.go`, therefore runs again when a package is added, moved or removed, without being named anywhere. Of 120 commits, 2 changed that, and each such commit runs everything once.

## Alternatives considered

- **Groups of four again**: four computers would still get an unproven build when the first one is busy.
- **Run every test for every commit**: this takes back what #1355 gained.
- **Put every file that is no Go file and lies outside `testdata` into the key**, so that a test may read such a file of another package: of the last 200 commits, 141 touched what the checks cover. 21 of them ran everything already, and 12 more would. It still misses a test that reads Go files of a package that it does not import, which is more likely.
- **Forget what passed after a day**: this would also notice another version of git, or a test that depends on the date. No commit is to blame for those, so it is left out.

## Consequences

- With several computers that are out of reach before the first that proves the build, each of them can take up to a minute before the next is asked.
- After the first start of the service with this version, the first computer is watched once more for the build that it has.
- The checks still do not notice when something on the computer changes that is no part of the commit, apart from the settings of Go.

## Verification

- `TestOnlyAProvenBuildReachesAllNodes`, `TestRestartGoesOnWatchingTheFirstNode`, `TestCheckRemembersOnlyWhatPassedAtOnce` and `TestRolloutAppliesABuild`, which crashes a running build under a second watch. All four fail with the code before.
