# Agent Note: Git defaults for new work

Status: implemented

## Problem

New work always started from the default branch of its repository, on a branch that began with `kaji/` or had only the name a model gave it. People whose team works from `develop`, or whose branches carry their name, corrected that for every task. A commit made in the Commit… window stayed on the computer until it was pushed by hand.

## Decision

- `DaemonConfig.Worktrees`, which held the folder of new worktrees, also holds a branch prefix, a base branch and whether a commit is pushed. They belong to the computer that runs the work, so the app, the phone, the `kaji` command, schedules and sessions that start others all follow them.
- The prefix begins every branch name Kaji makes up, also the better one a model finds later. Without a prefix nothing changes. A prefix has at most 30 characters: a worktree's folder takes 40 characters from its branch, and the part that tells two branches apart has to stay in it.
- The base branch counts in every repository that has it, on the computer or on origin. The others keep their own default branch. `git.BaseBranch` is asked wherever new work begins; `git.DefaultBranch` stays the answer where Kaji compares or decides whether work has landed, because a wrong answer there could delete something.
- A project keeps the branch it starts from (`Project.DefaultBranch`). When the choice changes, the daemon brings all projects in line and tells its clients. A client no longer writes that field back from an old copy.
- Pushing after a commit is off at first and concerns the Commit… window, the one place that commits and does not push. The button then says "Commit & push". It never forces, and it does not push the branch the work goes back to, where a push asks first in the rest of the app. A push that fails is shown as one, with the commit kept.
- Git itself judges the names (`git check-ref-format`), when they are chosen and not when the next session starts. `git.CheckBranchDefaults` does so for the app and for `kaji daemon config set`. Only a value that changes is judged, so a bad name that is in `config.yaml` already does not keep the daemon from starting.

## Alternatives considered

- A default for the remote as well. Kaji works with `origin` in some fifty places, among them the ones that decide whether work is safe to remove. A setting that only some of them follow would be worse than none.
- "The branch that is checked out" as base. It changes under the user's hands, so two tasks started one after the other would begin at different places.
- Settings of each project. The branch can already be chosen for each task, and is remembered for the project.

## Consequences

- `ServerFeatures.GitDefaults` tells a client that the computer knows the three settings; without it the app shows the folder alone.
- An older client that sends the folder alone changes none of them.
- A base branch chosen with `kaji daemon config set worktrees.base` while the daemon does not run is taken up when it starts.

## Verification required

- `TestNewWorkFollowsTheGitDefaults` in `packages/daemon/server`, `TestAutoBranchNamesDoNotCollide` in `packages/daemon/repo/git`, `TestSetRefusesBranchDefaultsGitDoesNotTake` in `packages/daemon/config`, `TestAutoNameKeepsTheStatusGitCouldNotRead` for the prefix of a name a model found.
- The scenarios `TestKajiShipPrimaryAction` (the window pushes, and does not on the default branch) and `TestKajiAcceptSettings`.
