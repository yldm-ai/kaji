# Agent Note: Bots of the owner reach each other as the owner's bots

Status: implemented

## Problem

A bot that got a message through `bot_message_bot` answered in a session with the role `incoming`, the one for people outside: `chatFor` knew only an empty source, schedules and group handoffs as the owner's own work. That session has no `bot_list_items`, although the prompt of the primary bot tells it to call that tool first, so the primary bot answered that it had no access to its work. A bot with a mode that asks was also treated as working for somebody outside. Each message started a session without what was said before, although the tool says that it goes on in the home session. Sessions of a bot in a project (`project`) and in a group of bots (`group`) lacked `bot_list_items` too.

## Decision

- A message of another bot (`bot` or `bot:<handle>`) is the owner's own work and gets the role `home`, unless it is marked untrusted. `MessageBot` marks it so when the caller works for somebody outside, as before, and then the role stays `incoming` with the mode for outside work.
- It goes on in the home session only when that session is idle, has nothing queued and was not stopped. Otherwise it gets a session of its own, which does not become the home session while there is one.
- `bot_list_items` is offered to the roles `home`, `project`, `group` and `look_around`. In a group it lists the items of that group, the same ones that `bot_update_item` may change there, and elsewhere those of no group. `incoming` and `worker` do not get it.

## Alternatives considered

- To offer `bot_list_items` to every role: whoever writes to a bot from outside could read the owner's work.
- To queue the message behind a busy home session: `wait` returns the end of the turn that runs, so the asking bot would get the answer to something else.
- To start a new session for every message: two bots could not refer to what they said before.

## Consequences

- The owner sees in the home session what other bots asked, with the line that says who asked.
- `workContext` still leaves the list of open work out of the prompt of a message from another bot. The bot reads it with the tool.

## Verification

- `packages/daemon/automation/bots/peer_message_test.go` and `TestBotListsItsOwnWorkWhereverItWorksForItsOwner` in `packages/daemon/agents/mcp/tools_bots_test.go`.
- `TestOutsideWorkGetsNoMoreThroughAnotherBot` covers that work from outside gains nothing through another bot.
