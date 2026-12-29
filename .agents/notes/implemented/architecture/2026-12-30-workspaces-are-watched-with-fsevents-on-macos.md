# Agent Note: Workspaces are watched with FSEvents on macOS

Status: implemented

## Problem

On macOS the daemon watched workspaces with fsnotify, whose kqueue opens every file of a watched folder. A checkout of Kaji has 4,500 to 6,000 entries, so about ten of them filled the budget of 60,000, and every further workspace was polled. A daemon with 32 live workspaces held 56,000 open files. Each start of a process copies that table, which made every git command of the daemon slower.

## Decision

`packages/daemon/internal/fsevents` watches with FSEvents and reports like fsnotify, so the workspace watcher keeps its own filter: a folder is reported only when it was added, and skipped and ignored folders never are. The package calls the system through `purego`, which the daemon already uses, because the daemon is built without cgo.

- Every topmost folder has a stream of its own that serves the folders added below it and ends with the last of them. A stream is never replaced.
- Events carry real paths. They are mapped back to the names under which the folder was added, so a workspace opened through a link such as `/tmp` works.
- The streams report on a run loop that has a thread of its own, and never on a dispatch queue. The threads of such a queue take no signals, but Go counts each one it sends to preempt a thread that runs Go code, and `syscall.Exec` waits until all have arrived. A daemon that had watched anything therefore hung when it was to replace its program by the next version, and no Mac that watched with FSEvents could be updated by a rollout or by itself (0.2.3.157 to 0.2.3.163).
- The flags of FSEvents add up over several changes of a path. Whether it came or went is read from the disk.
- FSEvents does not tell that the topmost folder itself is gone. The watcher looks every two seconds.
- Where the system lost events, the watched folders concerned are reported as created, which makes the workspace watcher walk them again.

FSEvents is delivered by one system service for all programs. On one of our build computers that service is overloaded and events take up to ten seconds. The daemon therefore tries it once at its start with five files in a temporary folder. If one of them takes longer than 300 ms, it keeps to kqueue with the budget and the polls as before. The start of the daemon does not wait for this; only the first watches do.

A workspace may have 20,000 folders with FSEvents, which bounds the memory when somebody opens their home folder. Files do not count.

## Alternatives considered

- **`sgtdi/fswatcher`**: its FSEvents part needs cgo.
- **`ironpark/fswatch`**: it uses `purego` too, but was first published this month and has no known users. The part of it that keeps no list of all files only names the topmost folder and not what changed there, which the watcher needs to follow new folders.
- **`fsnotify/fsevents`**: needs cgo.
- **One stream for all folders, replaced when one is added**: events between the two streams were lost in tests, also with the number of the last event and a flush of the old stream.
- **The flag that tells when a watched folder moves (`WatchRoot`)**: it opens every folder on the way to the watched one. Sixty workspaces took 720 open files.
- **FSEvents without the trial**: on the overloaded computer changes would show seconds late, where kqueue is prompt.
- **FSEvents for the files that are open in an editor (`files.Observer`)**: it watches a few folders at a time, and its 60 ms are worth more there than the open files.

- **A dispatch queue, which Apple recommends in place of the run loop**: its threads keep the daemon from replacing its program, as above. `FSEventStreamScheduleWithRunLoop` is deprecated since macOS 13 and still there.
- **`asyncpreemptoff`, or an `execve` past Go's own**: the first takes preemption from the whole daemon, and the second brings back the crash that Go waits for (golang/go#41702).

## Consequences

- On macOS no workspace is polled because of its size, and the open files of the daemon no longer grow with its workspaces.
- The choice holds until the daemon starts again. When the system service becomes slow later, changes show with the rescan every 30 seconds at the latest.
- A change of a file that was created shortly before can be reported as a new file once more. The workspace is then reported although its status is the same.

## Verification

- `TestTheProgramCanBeReplacedWhileFoldersAreWatched` replaces the program of a process that watches 40 folders. On a dispatch queue it hung nearly every time.
- The tests of `internal/fsevents` with and without cgo, on Apple silicon and Intel. They are skipped on a computer whose FSEvents come late.
- `TestWorkspaceWatcherOpensNoFilesOnMacOS`, `TestWorkspaceWatcherLeavesAnIgnoredBuildAlone`, and the existing tests of the watcher, which run with FSEvents on macOS now. Those of the budget and of the daemon's own database still use kqueue.
