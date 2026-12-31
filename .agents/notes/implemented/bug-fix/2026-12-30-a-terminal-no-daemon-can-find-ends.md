# Agent Note: A worker that no daemon can find ends

Status: implemented

## Problem

A terminal runs in a worker of its own, detached from the daemon, so that it outlives a restart. A daemon finds it by two files: the metadata in `terminals` of its home, which names the socket. When a home is deleted with a terminal open, both are gone, and nothing can reach the worker or end it. It waited for a connection for good. Release checks that stop their daemon and delete their home left 56 workers on one Mac, each with a shell, 610 MB of memory together, and one more came every 13 minutes. [Another note](../process/2026-12-29-what-a-test-starts-ends-with-it.md) covers the test binaries, but a real daemon has no test process to end with.

The same wait lost terminals that somebody still used: for a home with a long path the socket is in `/tmp`, and a system that cleans `/tmp` removes it after some days. The next daemon then took the worker for dead and deleted its metadata.

The agent of a session runs in such a worker too. It ends by itself when it is idle, but not while it has finished work that no daemon took, for which it waited seven days, or while a turn waits for an answer. Eight of them were left on one cloud node after a check deleted its homes, 80 MB each, and they too lost their socket in `/tmp` for good.

## Decision

The worker of a terminal and the one of an agent look at their two files every minute (`packages/daemon/internal/workerfiles`).

- **Both gone ends it**: after ten checks in a row, all without a daemon connected, it ends its program as closing the terminal or stopping the session does, and itself. A single check in which a file is there or a daemon is connected starts the count again. A terminal that ends wrongly is much worse than one that is left over for some minutes.
- **Only the socket gone makes it listen again**, also while a daemon is connected. An update replaces the daemon within a second, so the socket has to be there before.
- **Gone means that the files are known not to exist.** Any other error, such as no permission or a network disk that does not answer, says nothing and starts the count again.
- **A home that is away keeps its terminals.** The worker holds the folder of the metadata open and also looks for the metadata there. In a home that was moved it is still found, for as long as the home is somewhere else. A disk that was taken away answers with "not a directory" there instead of a missing file, however long it is away. A home that is deleted and put back, as when it is restored from a copy, has ten minutes.

## Alternatives considered

- **Only the socket**: it is one file, and enough for the leftovers. It is the one that a cleaner of `/tmp` removes, and then a terminal in use would end.
- **End with the daemon, or some time after it**: no files to look at. A terminal is there to outlive the daemon, also over a night in which nobody starts it.
- **Compare the disk of the home with the one it was on**: it tells a disk that is away without holding a folder open. It says nothing about a moved home, and the number of a disk can change when it comes back.
- **Collect such workers from the daemon**: garbage collection could look for them in the list of processes. It would have to judge workers of other homes, whose daemon may just be away.
- **Close the terminals when a daemon stops**: it is what the scripts of the release checks should do, but a killed daemon cannot, and an update must not.

## Consequences

- A worker whose home was deleted ends about ten minutes later, and its shell with it. Programs that ignore the end of their terminal go on, as after closing one.
- A disk with a home on it cannot be ejected while one of its terminals runs, only by force. That was so before, since the socket is on that disk too, except for a home whose path is too long for one.
- A home that was moved while its terminals ran, and in which a daemon then starts, still loses them: the metadata names the socket at the old place, so that daemon deletes it. The workers end after that instead of staying for good.
- An agent whose home was deleted stops in the middle of its turn. Without a home nobody could see it, answer it or stop it, while it went on changing files.
- Workers of earlier versions do not look, and stay until somebody ends them.

## Verification

`TestAWorkerWhoseHomeIsDeletedEnds`, `TestAWorkerWithADaemonOutlivesItsFiles`, `TestAWorkerWithoutItsSocketListensAgain` and `TestAWorkerWaitsForItsHome` run real workers with a shorter interval. In `agentworker`, `TestAWorkerWhoseHomeIsDeletedEnds`, `TestAWorkerWithADaemonOutlivesItsFiles` and `TestAWorkerWithoutItsSocketIsFoundByTheNextDaemon` do so with a whole daemon. `TestAWorkerWaitsForItsHome` moves a home away and back, and deletes and restores one four times. That a disk taken away by force is not taken for a deleted home was tried once with a disk image on macOS.
