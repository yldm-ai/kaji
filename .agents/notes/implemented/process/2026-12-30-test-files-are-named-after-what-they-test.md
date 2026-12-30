# Agent Note: Test files are named after what they test

Status: implemented

## Problem

The performance work goes in numbered rounds, and each round put its tests into files with its number: `perf_pass21_test.go`, `pass9_perf_test.go`, `perf_parity_pass6_test.go`. On 2026-12-30 there were 173 of them in six spellings, with 56 added within 12 hours. Most hold benchmarks, but regression tests lay among them. Who changed the order of the diff had no reason to look for its test in `perf_pass21_test.go`, and `TestPass9StateParity` checked eight unrelated things under one name.

## Decision

- `TestFilesAreNamedAfterWhatTheyTest` refuses a test file with `pass` and a number in its name, in the whole repository. Tests go into the test file of their subject, benchmarks into `perf_bench_test.go` of the package.
- The files from before are listed in `packages/daemon/release/devrelease/testdata/numbered_tests.txt`. The list only gets shorter: the test also fails for a listed file that is gone.
- The test lies in `devrelease` because a rollout runs the tests of that package again when any file changed. The tests of other packages it skips while the package itself is the same. A rollout does not check out the clients, so it does not stop for one of their files.
- In the clients, the files that held only regression tests are split into the test files of their subjects. `apps/studio/internal/studio/perf_parity_pass8_test.go` waits for work in progress on it.

## Alternatives considered

- **Rename all 173 files at once**: rounds were still running in several worktrees and changed the same files. Their benchmarks can move when somebody edits the package.
- **Only write the rule down**: files of this kind were added several times a day by sessions that follow the files they find.

## Consequences

A branch from before the check that adds such a file fails on main until the file has another name. Whoever moves the last test out of a listed file also takes its line out of the list.

## Verification

`TestFilesAreNamedAfterWhatTheyTest` was run with one more such file, with a listed file taken away, and without the directories of the clients.
