# Agent Note: Run what the project declares

Status: implemented

## Problem

A workspace without scripts in `kaji.yaml` offered five scripts of its `package.json` by name, or two commands for Go. Everything else a project declares was missing: other scripts, a Makefile, cargo. The scripts ran with npm also where the lockfile belongs to pnpm, yarn or bun, and a repository with a `package.json` and a `go.mod` got only the first.

## Decision

- Without scripts in `kaji.yaml` or `paseo.json`, Scripts offers the scripts of `package.json`, the targets of the Makefile, `cargo run` and `cargo test`, `go test` and `go vet`, all of them together, at most 12 for each tool.
- Scripts of `package.json` run with the package manager that new worktrees are installed with (`worktree.PackageManager`). Those the package manager runs by itself, around others or at an install, are left out. The usual ones come first.
- From a Makefile come the targets named in `.PHONY`, as the others are files. One without `.PHONY` offers the targets that do not look like a file.
- Nothing of the project runs to find the commands. The files are read, and `make` is not asked, because it evaluates parts of a makefile before it answers.
- Offers are only offers: a person or a session starts one, and a workspace from an unknown fork refuses to run them, as with every script. The command stands beside its name in the pane, in the menu of the header and in the tooltip of its button.
- A name from the project is written into the command as one quoted word (`mvdan.cc/sh/v3/syntax`). Names that start like an option or hold characters nobody can see are not offered, and neither are names on Windows that cmd could read as more than a name.

## Alternatives considered

- **The Makefile parser of checkmake**, a maintained one in Go: it is made for a linter, takes a path instead of the text it was given, and does not end on a line over 64 KB, which a file of the project could use to hang the daemon. Only names are needed here, and a name that is read wrongly fails when it is started.
- **`make -pn` or `just --dump`** list everything exactly, and need the tool. The first one runs `$(shell …)` parts.
- **justfile and Taskfile**: no parser for Go that is maintained, or a command each. They can follow when somebody asks.
- **Writing the commands into `kaji.yaml`**: the list would be old as soon as the project changes.

## Consequences

- The ID of a command is its name in its tool. When two tools have a `test`, the later one is `make:test` or `go:test`.
- A project with a `dev` or `run` command gets the run button in the header.
- `kaji script ls` and `list_workspace_scripts` list the same commands.

## Verification

`TestDeclaredCommands`, `TestDeclaredCommandsAreBounded`, `TestDeclaredCommandsFollowTheProject`, `TestShellWordOnWindows`, `TestSuggestSetup`, and the scenario of the header's run button.
