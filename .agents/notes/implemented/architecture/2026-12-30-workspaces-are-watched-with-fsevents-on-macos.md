# Agent Note: Workspaces are watched with FSEvents on macOS

Status: implemented

## Problem

On macOS the daemon watched workspaces with fsnotify, whose kqueue opens every file of a watched folder. A checkout of Kaji has 4,500 to 6,000 entries, so about ten of them filled the budget of 60,000, and every further workspace was polled. A daemon with 32 live workspaces held 56,000 open files. Each start of a process copies that table, which made every git command of the daemon slower.

## Decision

`packages/daemon/internal/fsevents` watches with FSEvents and reports like fsnotify, so the workspace watcher keeps its own filter: a folder is reported only when it was added, and skipped and ignored folders never are. The package calls the system through `purego`, which the daemon already uses, because the daemon is built without cgo.

- Every topmost folder has a stream of its own that serves the folders added below it and ends with the last of them. A stream is never replaced.
- Events carry real paths. They are mapped back to the names under which the folder was added, so a workspace opened through a link such as `/tmp` works.
- The flags of FSEvents add up over several changes of a path. Whether it came or went is read from the disk.
- The events arrive in a run loop on a thread of the daemon's own, and streams are started and ended there too. The first version used a dispatch queue, whose threads belong to the system. macOS lets no signal reach those. Go counts the signals with which it interrupts its threads and waits for all of them before `syscall.Exec`, so a daemon that had seen a few events hung forever when it was to change its version, on three computers at the first update after it.
- FSEvents does not tell that the topmost folder itself is gone. The watcher looks every two seconds, apart from the events, because a network volume that does not answer holds up the look.
- Where the system lost events, the watched folders concerned are reported as created, which makes the workspace watcher walk them again.

FSEvents is delivered by one system service for all programs. On one of our build computers that service is overloaded and events take up to ten seconds. The daemon therefore tries it at its start with five files in a temporary folder. If one of them takes longer than 300 ms, it begins with kqueue, the budget and the polls as before, and tries again after a minute, then after two, and so on up to every half hour. Once the events are in time, all workspaces are set up anew with FSEvents and read once, for what changed in between. The first version tried it once. In the log of a Mac in daily use, two starts of the daemon in one day were late, and each kept to kqueue until the next start. The start of the daemon does not wait for this; only the first watches do.

A workspace may have 20,000 folders with FSEvents, which bounds the memory when somebody opens their home folder. Files do not count.

## Alternatives considered

- **`FSEventStreamSetDispatchQueue`**, which Apple recommends over the run loop: see above.
- **`sgtdi/fswatcher`**: its FSEvents part needs cgo.
- **`ironpark/fswatch`**: it uses `purego` too, but was first published this month and has no known users. The part of it that keeps no list of all files only names the topmost folder and not what changed there, which the watcher needs to follow new folders.
- **`fsnotify/fsevents`**: needs cgo.
- **One stream for all folders, replaced when one is added**: events between the two streams were lost in tests, also with the number of the last event and a flush of the old stream.
- **The flag that tells when a watched folder moves (`WatchRoot`)**: it opens every folder on the way to the watched one. Sixty workspaces took 720 open files.
- **Several trials at the start before the choice**: the first watches wait for the choice, and nobody knows for how long the events stay late.
- **FSEvents without the trial**: on the overloaded computer changes would show seconds late, where kqueue is prompt.
- **FSEvents for the files that are open in an editor (`files.Observer`)**: it watches a few folders at a time, and its 60 ms are worth more there than the open files.

## Consequences

- On macOS no workspace is polled because of its size, and the open files of the daemon no longer grow with its workspaces.
- The choice of FSEvents holds until the daemon starts again. When the system service becomes slow later, changes show with the rescan every two minutes at the latest (see "Quiet workspaces are not read again").
- A change of a file that was created shortly before can be reported as a new file once more. The workspace is then reported although its status is the same.

- `FSEventStreamScheduleWithRunLoop` is marked as deprecated since macOS 13. Should a later macOS lose it, `fsevents.New` fails and the daemon keeps to kqueue.
- FSEvents leaves idle threads of low priority behind, which are lifted before the daemon replaces its program, see [the replacement of the daemon](../bug-fix/2027-01-01-no-idle-thread-holds-up-the-replacement.md).
- Whatever else may hang the change of the version: after a minute the daemon ends (`selfupdate.replaceProgram`), and launchd or systemd starts it again.

## Verification

- `TestAProgramThatWatchedCanBeReplaced` starts a program that watches, collects garbage all the time and replaces itself. With the dispatch queue it hung each time.
- The tests of `internal/fsevents` with and without cgo, on Apple silicon and Intel. They are skipped on a computer whose FSEvents come late.
- `TestWorkspaceWatcherTriesTheBetterOneAgain` starts with a system that is late and has it in time later; `TestAFolderThatDoesNotAnswerHoldsUpNoEvents` blocks the look at one folder.
- `TestWorkspaceWatcherOpensNoFilesOnMacOS`, `TestWorkspaceWatcherLeavesAnIgnoredBuildAlone`, and the existing tests of the watcher, which run with FSEvents on macOS now. Those of the budget and of the daemon's own database still use kqueue.
