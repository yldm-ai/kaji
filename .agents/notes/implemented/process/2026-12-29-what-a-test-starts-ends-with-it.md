# Agent Note: What a test starts ends with it

Status: implemented

## Problem

Some tests start real daemons and terminal workers, in copies of the test binary. These are detached, since a daemon outlives the program that started it and a terminal outlives the daemon. The tests stop them in their cleanup, which does not run when the test process is killed, and finds nothing yet when a daemon on a busy computer comes up after the test gave up on it.

A daemon that a killed `TestRolloutAppliesABuild` left on a Mac ran for 27 hours. It collected garbage there, as a real one does: 111 times it removed entries from the build caches of the user, 729 GB in all, under the rule of that time, which let entries go after 30 minutes on a low disk although builds may still use them.

## Decision

- **A process of a test ends with the test process.** `daemontest.EndWithTests`, called first in `TestMain`, gives the ID of the test process to everything that it starts. Whatever runs with such an ID looks twice a second whether that process is there, and else closes as after `kaji daemon stop`, or exits after ten seconds.
- **A test has no access to the caches and temporary files of the user.** In a test binary (`testing.Testing()`), and so in the daemons that it plays, garbage collection finds build caches only when a test names some, and leaves the temporary directory alone unless the test set one of its own. This is in the daemon and not in the tests, so that none can forget it.

## Alternatives considered

- **Better cleanup in each test**: it covers no killed process, which is the case that left the daemons.
- **A pipe or a file lock that the test process holds**: it does not depend on process IDs. It would have to be passed on through every start of a daemon, including the one by which a daemon continues in another build.
- **Not starting the daemon detached in tests**: then they would test another start than the one that ships.
- **`gc.auto` off in the homes of the tests**: each test would have to remember it, and the setting would no longer be the one that ships.

## Consequences

- A test binary that plays a daemon has to call `EndWithTests`, else it can leave one behind. It cannot touch the caches in either case.
- A daemon that a test forgot runs until the whole test binary ends.
- A daemon that was stopped with SIGSTOP does not look any more. Only `TestRolloutAppliesABuild` does that.

## Verification

`TestADaemonEndsWithItsKilledTest` kills a test process beside a daemon that closes and one that ignores being asked. `TestCollectionOfATestLeavesTheAccountAlone` collects with a cache and a temporary file in the places of the user.
