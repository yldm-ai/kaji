# Agent Note: The files of a project come from its repository

Status: implemented

## Problem

Kaji shows what a project keeps for its tools to everybody who may look at the project: the scripts of `kaji.yaml`, `paseo.json`, `package.json` and `Makefile`, its prompts, its skills, its review checks and the subagents in `.claude/agents`. The readers of these files opened them by their path, so a link led wherever it pointed, and an error of the parser quoted the text that it did not understand. The files that a viewer opens by name were already held inside [the registered folder](2026-12-28-a-viewer-reads-the-file-that-was-checked.md); these were not.

## Decision

- **A project file is read through `realpath.ReadInRepository`**, and asked about through `realpath.StatInRepository`. A link may lead anywhere in the repository that the folder belongs to, which is the closest folder at or above it with `.git`, or the folder itself outside of a repository. A link that leads out is a `realpath.LinkError`.
- **It holds for everybody and not only for viewers.** The results are cached per folder and shared, and the same files start commands and go to model services.
- **A `kaji.yaml` that is such a link is an error, not a missing file**, where the reader has a way to say so. Falling back to `paseo.json` would run other commands than the project means.
- **Skill folders and subagents of the user** (`~/.agents/skills`, `~/.claude/agents` and the like) stay as they are. Many people link them to a folder of their dotfiles.

## Alternatives considered

- **Refuse links altogether**: a monorepo links the `kaji.yaml` or the skills of its packages to one place, which keeps working.
- **Check only the requests of viewers**: the readers do not know who asks, and their caches would have to.
- **Count the main checkout as part of a worktree's repository**: a link from a worktree into the main checkout is no longer followed. Git brings the tracked files into every worktree, so such a link is needed only for a file that is not committed.

## Consequences

- Somebody who links the `kaji.yaml` of a project to a file elsewhere on the computer reads that the link leads out of the project, and has to copy the file.
- A subagent that a project links from elsewhere is missing in the list of those that a message can call. Claude Code itself still finds it.
- Each reading opens the repository's folder once more. The scripts, prompts, checks and skills are cached by the state of their files, so this happens after a change only.

## Verification

`repository_links_test.go` in `scripts`, `worktree`, `prompts`, `review`, `metadata` and `profiles`, and `TestClaudeSubagentsThroughLinks` in `providers`, link each file once inside the repository and once out of it. With the readers as they were, the second half of each fails.
