# Agent Note: Full access counts for the running turn

Status: implemented

## Problem

An agent gets the mode of its session when a turn begins. A session switched to full access in the middle of a turn went on asking until the turn ended. Turns that wait for approvals last for hours, so the switch seemed to do nothing. Auto mode did not have the problem, because the daemon and not the agent decides in it.

## Decision

**The session manager allows what a running turn asks for once its session has full access** (`requestPermission`). A request that waits already keeps waiting: the user sees it and can answer it.

- A turn that began in full access is left alone. What an agent asks for then is what it asks for in every mode, such as a rule of its own settings.
- A turn that began in plan mode goes on asking, because the agent was told only to plan.
- A session held to reading is decided before.

## Alternatives considered

- **Tell the running agent about the new mode**: ACP agents can take one in the middle of a turn, but the others cannot, and a worker of an older build would not pass it on.
- **Answer the request that waits as well**: the switch would approve a command that the user may not have read.

## Consequences

- After a restart of the daemon the mode a surviving turn began in is not known. The daemon takes the present one for it, so such a turn asks again until it ends.

## Verification

`TestFullAccessCountsForTheRunningTurn` switches the mode between two requests of one turn, for turns that began in default, plan and full access.
