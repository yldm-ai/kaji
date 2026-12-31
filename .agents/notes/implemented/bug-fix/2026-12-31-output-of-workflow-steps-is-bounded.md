# Agent Note: The output of workflow steps is bounded

Status: implemented

## Problem

A run kept all that a shell step printed, in memory and in the store, and went whole to every client with each update and in each list of runs. The daemon closes a connection that has more than 8 MiB to send, so one step with a verbose build disconnected every open app when it ended, and again each time somebody opened the runs of that workflow.

## Decision

Two limits, for two uses:

- **What the run keeps**: `runShell` keeps 1 MiB of a command, its start and its end with a marker between them, by `worktree.Accumulator`, which setup commands use already. Later steps, conditions and prompts read this.
- **What a client gets**: `ForUpdate` and `ForList` cut the outputs of one message to a common budget, 256 KiB for an update and a quarter of `MaxOutboundBufferBytes` for a list. Below it nothing is cut. A list with more steps cuts each of them shorter.

## Alternatives considered

- **One small limit for both**, such as the 64 KiB of setup commands: simple, but workflows hand the diff of a pull request or a report to a session through a step's output, and that would lose its middle.
- **Bounding only what is stored**: runs that were saved before would go on closing connections.
- **A request for the whole output of one step**: no client shows more than the budget holds, so it can come when one does.

## Consequences

- A step that prints one JSON object of more than 1 MiB has no fields any more, since the object has a gap.
- The fields that a step's JSON gives and the outputs that a workflow names are not cut for clients. Each is at most as long as the output it comes from.

## Verification

`step_output_test.go` runs a step of 3 MB in both forms of a workflow and cuts a list and an update. `workflow_output_test.go` in `server` prints 9 MB with a connected client, which gets the end of the run and then the list over the same connection.
