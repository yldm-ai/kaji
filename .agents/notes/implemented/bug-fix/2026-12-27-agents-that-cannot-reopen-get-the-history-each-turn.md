# Agent Note: An agent that cannot reopen a conversation gets the history with each message

Status: implemented

## Problem

An ACP agent runs once for each turn and reopens its conversation with `session/resume` or `session/load`. Both are optional. An agent without them was given an empty session for every message: the chat above showed the whole conversation, the agent knew only the last line of it, and nothing said so. The recovery for a lost session (2026-12-26) had left this case out.

## Decision

- **The handle says it.** When the agent's initialize answer offers no way to reopen a session, the handle of its new session carries `neverReopens` in its metadata. It is stored with the session, so it survives a restart of the daemon, a worker and an agent the session was switched away from.
- **The turn starts with the history.** `runProviderTurn` treats such a handle as lost before the agent starts, so the agent runs once and not twice. The history is the one of a provider switch, within the same token budget. A try after a passing failure does the same, and includes what the turn has already done.
- **A failed reopening is never passed over.** An agent that answers that it has no such call, whatever it offered, ends the try with `SessionLostError` and the same prompt goes to a new session with the history.
- **It is said once.** The first message this happens to has the row "Started a fresh session with the chat history" with the reason below it; the row names the provider, so another agent of this kind gets its own.

## Alternatives considered

- **Keep the agent's process between turns**, as Alma does for ten minutes: the conversation would be whole while the process lives and gone after it, so the history is needed all the same, and each idle session would hold a process.
- **A row with every message**: true, but it says nothing new after the first.
- **Refuse such agents**: they work well for single questions.

## Consequences

- The agent knows the conversation as text within the handoff budget, and each message costs the tokens of that history again.
- An agent that reopens sessions without offering it is no longer asked to: the protocol forbids the call then.
- An agent that learns to reopen sessions with an update does so from the second message after it.

## Verification

`TestACPWithoutReloadIsTold` covers what the agent answers, `TestAgentThatNeverReopensGetsTheHistoryEachTurn` and `TestAgentThatNeverReopensIsTriedAgain` the session, `TestKajiLostSession` the row in the app.
