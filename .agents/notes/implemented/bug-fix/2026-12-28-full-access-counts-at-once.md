# Agent Note: Full access counts for the running turn

Status: implemented

## Problem

An agent gets the mode of its session when a turn begins. A session switched to full access in the middle of a turn went on asking until the turn ended. Turns that wait for approvals last for hours, so the switch seemed to do nothing. Auto mode did not have the problem, because the daemon and not the agent decides in it.

## Decision

**The session manager allows what a running turn asks for whenever its session has full access** (`requestPermission`), whether the turn began in full access or switched to it mid-turn. A request that waits already keeps waiting: the user sees it and can answer it.

- Updated on 2027-01-01: previously a turn that began in full access was left alone by the session manager (`began != mode`), relying solely on each adapter to intercept callbacks. Any adapter, plugin, or custom harness that still sent a permission request on a turn started in full access therefore raised an approval card. `requestPermission` now auto-approves any non-`readOnly`, non-`switch_mode` request in `full-access` (or a native full-access alias) whenever the turn did not begin in `plan`, while `tool_hooks` (`before`) still run beforehand. Questions, plans and choices still go to the user.
- A turn that began in plan mode goes on asking, because the agent was told only to plan.
- A session held to reading is decided before.

## Alternatives considered

- **Tell the running agent about the new mode**: ACP agents can take one in the middle of a turn, but the others cannot, and a worker of an older build would not pass it on.
- **Answer the request that waits as well**: the switch would approve a command that the user may not have read.

## Consequences

- A turn started in full access no longer stalls on an approval card even if a provider adapter or plugin forwards a tool permission request.
- After a restart of the daemon, a turn that began in `plan` mode still relies on `attachState.Mode` ([2026-12-28-full-access-holds-after-an-update](2026-12-28-full-access-holds-after-an-update.md)) so it keeps asking until it ends.

## Verification

`TestFullAccessCountsForTheRunningTurn` verifies switching into full access mid-turn for `default` (1 prompt) and `plan` (2 prompts), and 0 prompts for a turn that began in `full-access`.
