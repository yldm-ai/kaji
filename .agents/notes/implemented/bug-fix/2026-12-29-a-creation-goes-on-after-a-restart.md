# Agent Note: A creation goes on after a restart

Status: implemented

## Problem

A daemon that stops ends the `git worktree add` of every workspace being created, removes what git made so far, and marks the receipt of the creation as one that may run again. The client sends its request to the next daemon, which then does the work. `creationService.close` waits at most four seconds for this, because the app kills a daemon that takes longer than eight.

On a busy computer the cleanup can take longer. The receipt then still said that the workspace was being made, and the next daemon could not know what the last one had left: a half-made folder, git's record of it, a branch. So it answered `workspace_request_outcome_unknown`, which is final by design, and work that was placed on that computer failed. Computers restart at every release, often under load. `TestPlacedWorkSurvivesARestartOfItsHost` failed once this way.

## Decision

The creation writes down what it is about to make, and the next daemon uses that to finish the cleanup.

- **A journal for each creation.** `creations/<identity>` in the home folder of the daemon holds the repository, the folder and whether it was there before, the branch, whether the creation makes it, and the commit it starts from. `git.addWorktree` writes it before git changes anything, says in it when the removal begins, and writes that nothing is left once a failed creation is cleaned up. The service deletes the file when the receipt says how the creation ended.
- **An empty journal says nothing.** `addWorktree` empties it, down to the disk, before it returns a finished worktree. From then on hooks, the setup and people may work in it, so a daemon that is stopped between that moment and the registration of the workspace still leaves an unknown outcome.
- **The journal is locked by whoever is at work.** git and its hooks inherit the locked file, so the lock is held until the last of them ends, also when the daemon is gone. A git that is asked to stop removes its folder at the end, and must never do so to the worktree that the next daemon makes at the same path.
- **The next daemon decides at its start.** `recoverCut` starts `git.DiscardUnfinishedWorktree` for each journal of a receipt that was cut off, in the background and outside the lock of the service. `create` waits for the decision and then runs the request again; `subscribe` answers that the creation is under way and followers get the decision. A daemon that is stopped before it has decided leaves the receipt as it is. So does one that stops while its own creation ends in doubt: its store closes at the same time, so it can no longer look up whether the workspace was registered, and an unknown outcome would be final.
- **In doubt it stays unknown, and nothing is touched.** That is the case when

  | what | is |
  |---|---|
  | the journal | empty or unreadable, or still locked after a minute |
  | git's record of the folder | on another branch or another commit, or the main checkout |
  | the branch the creation made | at another commit, or checked out somewhere else |
  | the folder | a repository of its own, a link, on a disk that is not connected, or a worktree newer than this daemon |
  | a file in the folder | changed, new and not ignored, or ignored without a copy in the main checkout (build output does not count) |
  | after the removal had begun, a file | newer than that moment |

  A branch that was there before the creation is never deleted, and an empty folder that was there before is put back.

Folders of several repositories, worktrees of a worktree manager plugin, and a creation that is cut off before git is asked for the worktree keep no usable journal and stay as they were.

## Alternatives considered

- **Keep the record in the creation receipt.** It is the obvious place and needs no file. But a lock that outlives the daemon needs a file anyway, and a database that is restored from an older copy would bring back a record of a worktree that is long finished and in use.
- **Wait longer in `close`.** The app kills the daemon after eight seconds, and a cleanup has no upper bound.
- **Run the request again without cleaning up.** The folder would be taken, or a new branch would be left behind for every restart.
- **Remove whatever is at the path.** The daemon that made it did just that, moments before. The next one may come much later, when a person has found the folder.

## Consequences

- A restart in the middle of a creation no longer fails work, however long the cleanup takes.
- A hook that leaves a process running in the background, or a file watcher that git starts, keeps the lock. After a cut-off creation the outcome is then unknown after a minute instead of at once.
- On Windows a process does not get the lock along with the file, so the daemon keeps no journals there and the outcome stays unknown as before.
- **Known limit:** when git itself refuses because somebody else made the branch or the folder in the same moment, and the daemon is killed in the instant before it has written that down, the journal still claims them. A folder with anything in it stays all the same; a branch is deleted only when it is at the very commit the creation wanted, so no commit is lost.

## Verification

- `TestCutOffWorkspaceCreationGoesOnInTheNextDaemon` and the "cut off" case of `TestPlacedWorkSurvivesARestartOfItsHost` stop a daemon that does not wait for the cleanup at all while a hook of real git runs, and start the next one at once.
- `worktree_unfinished_test.go` takes the journal as it was while a hook ran, damages or changes the worktree in each of the ways above, and looks at what is left.
- `TestCreationServiceRunsACutCreationAgain` covers waiting, following and both decisions; `TestCreationServiceLeavesACutCreationToTheNextDaemon` a second stop, and `TestCreationServiceDecidesNothingAfterTheStoreClosed` a creation that ends while the store closes.
- Without the recovery these tests fail with `workspace_request_outcome_unknown`.
