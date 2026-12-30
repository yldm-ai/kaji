# Agent Note: A folder without git can become a repository from the app

Status: implemented

## Problem

Changes and Git of a workspace on a folder without git were empty, and the only way out was a terminal. After `git init` there, the project still counted as one without git until it was removed and added again, because `Project.IsGitRepo` was read only when the project was added. New sessions of it were therefore never offered a worktree.

## Decision

- **One button in place of the two panes.** `AppState.StartsRepository` is true once the host has said that neither the folder nor anything below it is a repository. Then Changes and Git show what is missing and a button, on the desktop and on a phone. `kaji checkout init` does the same.
- **`checkout.init.request` runs `git init` and nothing else.** The daemon commits nothing and writes no `.gitignore`: which files belong in the first commit is the user's decision, and the Changes pane shows them right after. `ServerFeatures.StartRepository` keeps the button away from older daemons.
- **Refused:** a folder inside another repository, and the home folder with everything around it, where the repository would take in all that the user has. A folder that is the top of a repository already is no error, so pressing twice on two devices is fine.
- **The first branch is `main`** unless the user set `init.defaultBranch`.
- **A project learns that it became a repository** whenever the status of its folder is read or pushed, whoever made the repository. It has to have a commit first: git cannot make a worktree of a repository without one, and the choice would only fail.

## Alternatives considered

- **Commit everything right away**, so that worktrees work at once: a folder that nobody prepared for git holds dependencies, secrets and build output, and the first commit keeps them for good.
- **Write a `.gitignore` for what is found**: helpful for `node_modules`, but a file in the user's folder that nobody asked for. A session does this better when asked.
- **Read `IsGitRepo` live wherever it is used**: right by itself, but every list of projects would then ask git about every folder.

## Consequences

- A project never goes back to one without git when its `.git` folder is deleted; the daemon checks the folder itself before it makes a worktree.
- A folder that holds repositories further down keeps its list and does not get the button. The command line can still make it a repository.

## Verification

- `TestInit` in `packages/daemon/repo/git`: branch, second call, nested folder, home folder, the user's own branch name.
- `TestInitRepository` in `packages/daemon/server`: the request, the changes that show before the first commit, and the project after it.
- `TestStartRepository` in `apps/internal/state`, and the scenario `TestKajiStartRepository` on the desktop and a phone.
