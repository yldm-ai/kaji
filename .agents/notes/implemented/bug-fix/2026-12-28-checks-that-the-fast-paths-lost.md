# Agent Note: Checks that the fast paths lost

Status: implemented

## Problem

Several reads of repositories no longer ask git but look at its files themselves, which is faster. A comparison with the versions before that found inputs that git, or the older code, refused and the direct reads accept:

- A review check in `.agents/checks` or `.kaji/checks` could be a symbolic link. The checks come with the repository, so a repository could put any file of the computer into the reviewer's prompt. The older code asked for a regular file with `Lstat`, the newer one with `Stat`.
- `.git/commondir`, or a `.git` file, could name any directory. With a `HEAD` alone it counted as the git directory, and the Git view of a paired client could read everything below it.
- A folder of a repository that a workspace opens through a link counted as outside of any repository: ignored files such as `.env` showed up in the search, and the folder had no change marks.
- Before a worktree is deleted, a repository inside it whose files are elsewhere (`core.worktree`) was judged by those other files, and a worktree on a ref of its own (`refs/worktree/…`) as one without a commit. Both could count as saved.
- A file that became a link, or the other way round, has two patches. In a diff of several files only the second was kept, so the deleted text was missing.

## Decision

The direct reads stay. Each of them answers only for what it fully understands and leaves the rest to git:

- A check is read only when its directory entry is a regular file.
- `openScopeDirect` needs a `HEAD` that names a ref or a commit, and `objects` and `refs` in the common directory, as git does. A config that cannot be read counts as one that may set `core.worktree`.
- Where no `.git` is above a folder by its name, the search goes on from where the folder really is.
- `directNestedLayout` leaves a repository to git whose config mentions a worktree or that has a `commondir`.
- Refs are read directly only when all worktrees share them and the name does not lead out of `refs`.
- Two patches of one path are joined.

## Alternatives considered

- **Ask git again everywhere**: it brings back a process for every listing and every scope.
- **Refuse links to checks only when they lead out of the repository**: the older code refused all of them, and a check is easily copied.

## Consequences

Opening a folder outside of any repository resolves its links once more. Repositories with `core.worktree`, or with a branch that has "worktree" in its name, take the slower way through git.

A repository that belongs to another user is still opened by the Git view, although git itself refuses it until it is marked as safe.

## Verification required

`TestLoadChecksReadNoLinks`, `TestOpenScopeTakesOnlyRepositories`, `TestAWorkspaceThroughALinkIntoARepository`, `TestAFolderThroughALinkIsInItsRepository`, `TestNestedRepositories`, `TestDirectReadsLeaveUnsharedRefsToGit`, `TestAFileThatBecameALinkShowsBothHalves`.
