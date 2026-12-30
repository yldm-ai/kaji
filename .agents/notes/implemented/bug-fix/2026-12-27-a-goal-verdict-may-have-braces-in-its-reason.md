# Agent Note: A goal verdict may have braces in its reason

Status: implemented

## Problem

A goal turn ends with a small JSON object that says whether the goal is reached. Agents are asked for a fenced block, but some reply with the bare object. That one was found by a pattern that allowed no brace inside it, so a reason such as "the parser closes every } it opens" hid the verdict. A fence inside the reason of a fenced block had the same effect. A turn without a verdict counts as progress when it used a tool, so a goal that was reached went on and cost further turns.

## Decision

Without a valid fenced block, `parseGoalVerdict` in `packages/daemon/agents/session/goal.go` steps back over the opening braces before the last `"goal_status"` and has the JSON decoder read one value from each. The first that is a valid verdict counts, which is the last one in the text, as before.

A test next to it settles a related question about stopping: a message sent with "stop and send" waits until the agent has stopped, however long that takes, and starts a turn of its own (`TestInterruptWaitsForTheStop`). The daemon did that already.

## Alternatives considered

- **Try each closing brace after the first opening one**, as Alma does: it reads the first object of the text, and a reply can quote an object before its verdict.
- **A pattern that knows about strings**: it would describe a part of JSON a second time, while the decoder knows all of it.

## Consequences

- Text that only looks like an object is given to the decoder too. It gives up at the first byte that is not JSON.
