# Agent Note: A workflow file does what it says, or is refused

Status: implemented

## Problem

A workflow of steps was saved without a look at its steps. A mistyped field was left out without a word, a shell step without a command was completed, two steps with one ID overwrote each other's output, and an unknown kind failed only in the run, which a trigger may start at night. A `cwd` in the file lost against the directory of the terminal that applied it, and against the workspace that was open when Run was pressed. A gate took any word as an answer and went on. A session step that named no provider ran the built-in demo agent, whose answer looks like one.

## Decision

- `normalizeSteps` checks a list of steps when it is saved, as `normalizeMachine` does for states, and `unknownField` names the line of a field that no workflow has.
- The folder that a file names is the workflow's folder everywhere: in `apply`, in `run`, for a trigger and for Run in the app. The directory of a terminal or the open workspace is only for a workflow without one. It is absolute or starts with `~`; the folder of a step may be relative to it.
- A gate takes only its choices, by ID or label, whatever kind of workflow it stands in.
- A session step without a provider runs the agent of the project that holds its folder, else that of the host (`protocol.AgentForDir`), as a board and a pull request do. The host for practice has the demo agent as its default, because it has no other.

## Alternatives considered

- **Warn about an unknown field and save the file**: `kaji workflow apply` runs in scripts, where nobody reads a warning, and the app has no place for one.
- **Refuse steps inside a condition that share an ID**: files use one ID in both branches on purpose, so that a later step reads whichever ran. Only the IDs of the list itself have to differ.
- **Refuse a session step without a provider**: every other way to start work on a host has a default, and files that rely on one exist.

## Consequences

A saved workflow keeps running as it was saved. One that has a mistake of this kind is refused the next time its file is saved or it is resumed, with the step and the line in the message.

## Verification required

`steps_test.go` in `packages/daemon/automation/workflows`, `TestAgentForDirIsThatOfTheProject` in `packages/daemon/server`, `TestCLIWorkflowRunsInItsOwnFolder` in `apps/cli` and `TestRunOfAWorkflow` in `apps/internal/ui/screens`.
