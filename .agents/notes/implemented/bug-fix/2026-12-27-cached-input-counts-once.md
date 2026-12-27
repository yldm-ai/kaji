# Agent Note: Cached input counts once, for every agent

Status: implemented

## Problem

`protocol.SessionUsage` keeps cached input apart from `InputTokens`, and the usage page and the budgets of goals and child sessions add up only the new input and the output. Three sources did not follow that:

- **Gemini CLI**, and every ACP agent that follows the current draft of the protocol, sends the cached tokens within `inputTokens`. Kaji counted them as input and again as cached input.
- **Muse** sends the cached tokens within `promptTokens`, and the cached part of each completion beside it. All of it counted as new input.
- **Kaji's own agent and the bots of an NSGo app** reported one number for the input, cached tokens included, with every kind of model service.

## Decision

- **For ACP the total decides.** The draft says that `inputTokens` and `outputTokens` add up to `totalTokens` and that cached tokens are a part of the input. OpenCode and older adapters send cached tokens beside the input and add them to the total. When the total is the sum of input and output, or there is none, the cached tokens are taken out of the input.
- **For Muse the cached part of each completion is added up** during the turn and taken out of the input. The running total of the session, from which a turn is counted, stays the one Muse reports.
- **`nsgo-agio` reports the cached part** (`agent.Event.Cached`, `transcript.Turn.Cached`), and Kaji takes it apart.

## What was right already

- **Codex** (app-server and `exec`): the cached part is taken out.
- **Claude Code**: the service itself reports cached input apart, and what is written to the cache counts as input.
- **Pi and OMP**: their session counts have `input` without `cacheRead`.
- **OpenCode**: cached tokens stand beside the input, and still do after this change.
- **Costs** are those the agents report. Kaji has no price formula of its own. The one in `nsgo-agio` prices cached, written and new tokens apart.
- **The usage page** adds input and output, and shows cached input as a number of its own.

Copilot and Cursor were not seen to send token counts. They would go the way of the other ACP agents.

## Alternatives considered

- **A list of agents that count one way or the other**: OpenCode and Gemini will change with the protocol, and custom ACP agents are not on any list.

## Consequences

- Turns recorded before this keep their numbers. The records do not say which part was cached.
- A token budget of a session with one of these agents lasts longer than before.

## Verification required

`TestACPPromptUsageCountsCachedInputOnce`, `TestACPProviderSessionStateTerminalsAndUpdates`, the Muse turn test and the turn tests of Kaji's agent and of the NSGo bots.
