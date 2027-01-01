# Agent Note: No idle thread holds up the replacement of the daemon

Status: implemented

## Problem

On a Mac with a load of several hundred, the daemon often did not answer for up to a minute when it changed its version, until its own time limit ended it. It hung in `execve`. macOS replaces a program only after every other thread has ended, for which each needs the processor once more. FSEvents does its work on queues of the system, and the idle threads of these queues stay for a while at priority 4, which a busy computer does not run for minutes. Ending a stream is enough to leave two of them behind, and the daemon ends all its streams right before it replaces itself.

## Decision

`selfupdate.replaceProgram` lifts every thread of low priority to that of the others right before `exec` (`threads_darwin.go`). It finds them with `task_threads` and `thread_info`, and lifts them with the call of the kernel behind `pthread_override_qos_class_start_np`. Everything that replaces the daemon goes through there: an update, a way back and a restart.

The call is `__bsdthread_ctl`, which Apple does not document. Should a later macOS lose it or refuse it, the daemon is replaced as before, with the time limit as the way out.

## Alternatives considered

- **`pthread_override_qos_class_start_np`**, which is public: it takes a pthread. A thread that the system has created but not yet run has none, and under such a load that is common. It would also read the memory of a thread that may end at any moment.
- **Waiting for the idle threads to end before the daemon stops**: they were still there after six seconds, and do not end either while the computer is busy.
- **Watching without FSEvents**: see the note on FSEvents; the system uses such threads for more than that.
- **Ending instead of replacing**, which does not wait for these threads: launchd starts the daemon again, but the listener and the running scripts are lost, and a daemon that no service runs would stay away.

## Consequences

- The lift stays when `exec` fails and the daemon goes on. It only concerns a few idle threads.
- Code of the daemon that replaces its program uses `selfupdate.Exec` and not `syscall.Exec`.

## Verification

- `TestNoThreadOfLowPriorityHoldsUpTheReplacement` has the system start a thread for background work and looks at the priorities at the moment of the replacement.
- `TestAProgramThatWatchedCanBeReplaced` uses the daemon's way now. At a load of 470 to 970 it passed eight times in a row; with `syscall.Exec` it hung at a load of about 570.
- A small C program that ends FSEvents streams and replaces itself, at a load of about 500: three runs without the lift each hung for more than three minutes after about 70 replacements; 450 replacements with it took at most 0.11 s.

See also [the process list](2026-12-31-the-process-list-never-waits-on-a-mac.md) and [the watching with FSEvents](../architecture/2026-12-30-workspaces-are-watched-with-fsevents-on-macos.md).
