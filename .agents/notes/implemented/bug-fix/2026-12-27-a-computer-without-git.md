# Agent Note: A computer without git

Status: implemented

## Problem

Without git every question about a repository simply failed, and Kaji took that for the answer "not a git repository". A new user with a Mac that has no Command Line Tools saw that wrong reason for each of their projects, and each look at a folder started `/usr/bin/git`, which on such a Mac only opens Apple's dialog. Whether a project is a repository was stored when it was added and never corrected, so worktrees stayed away after git was installed, or after `git init`.

## Decision

- The daemon starts git through `gitbin.Command`, which fails with one clear error before anything runs when the computer has none. On macOS `/usr/bin/git` counts only when `xcode-select -p`, which opens nothing, names tools that hold a git.
- `CheckoutStatus.gitMissing` says that nobody can tell whether the folder is a repository. It is a fact of the computer the daemon runs on, so the text names that computer. It is also said of a repository that was known before git was removed, and `kaji checkout` says it in place of "not a git repository".
- The Git and Changes panes, on the desktop and the phone, then hold that sentence and one button to git's own installation page. On Home it stands in the place of the worktree switch.
- The app looks again when a workspace or project is opened and when the user comes back to the window. There is no timer.
- A status request corrects the project of its folder: it becomes a repository, with its default branch and remote, once it has a commit. It does not stop being one when its `.git` goes away. A daemon without git changes nothing.

## Alternatives considered

- Offering to run the installation: it needs a password or opens a dialog of the system, on a computer that may be another one.
- Looking for git once at the start: an installation would need a restart to be seen.

## Consequences

- An older app shows a computer without git as before.

## Verification

- `TestGitIsFoundOnceItIsInstalled`, `TestAppleGitNeedsTheDeveloperTools` in `packages/daemon/internal/gitbin`, `TestStatusSaysThatGitWasRemoved` in `packages/daemon/repo/git`, `TestNotARepoSaysWhenGitIsMissing` in the CLI, `TestProjectBecomesARepository` in the server.
- The scenario `TestKajiMissingGit`.
