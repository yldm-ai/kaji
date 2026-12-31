# Agent Note: A workflow refuses inputs it does not read

Status: implemented

## Problem

`kaji workflow run`, the `run_workflow` tool and the RPC behind both took any name as an input. A mistyped one had no effect: the run started with the default, or with an empty text in the middle of a prompt or command, and nothing said so. A workflow file with a mistyped field is refused.

## Decision

- `Engine.RunFor` refuses a name that the workflow neither declares under `inputs` or `variables` nor reads in one of its expressions. The message lists the names it takes. It comes before the check for required inputs, which would report the right name as missing and not the wrong one.
- What a workflow reads counts as declared. `inputs` is optional, and `${{ inputs.pr }}` or `{{title}}` without it has always worked. It also lets somebody start a workflow by hand with the values of its trigger, such as `event.name`. A variable named like the whole text between the braces counts too, such as `1` for `{{1}}`, because a template looks that up first.
- A trigger starts its runs with `Engine.RunTriggered`, which refuses no name: a webhook and a hook hand over all they know of the event, and a workflow reads what it needs. `run_workflow` is no trigger, also when the session that calls it works for an automation.

## Alternatives considered

- **Only declared names**: simpler to say. It breaks every saved workflow that reads a name without declaring it, and the start of a webhook workflow by hand.
- **A warning in the run**: the run has done its work by the time somebody reads it.
- **The check in the command line**: the tool for agents would still take any name.

## Consequences

- A script that passes a workflow more than it reads fails now and has to leave the rest out.
- A place in a workflow that reads variables in another way than through an expression has to be added to `inputNames`, or its names are refused.

## Verification

`TestRunRefusesUnknownInputs` goes through declared, read and unknown names and a trigger with names that nothing reads. `TestCLIWorkflowRunRefusesUnknownInputs` does the same through the command line and a daemon.
