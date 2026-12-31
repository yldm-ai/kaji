# Agent Note: A bot's webhook answers only that the event was taken

Status: implemented

## Problem

The answer to a signed delivery was the daemon's own record of the chat: the whole bot with its folder, persona, model and rules, and the whole session with its folder. The sender is a service outside, which may log or show the answers it gets, and can do nothing with any of it.

## Decision

- **A delivery that woke the bot is answered with `{"ok": true, "sessionId": "..."}`**, status 200. The session is the one thing that somebody with access to the computer can look up later, such as from the sender's log.
- **It holds for every connector that is reached at `/hooks/bots/`**: Slack, GitHub and Linear are answered the same way as a plain webhook. Ignored deliveries, the challenge of Slack and refusals stay as they were.

## Alternatives considered

- **The same shape with fewer fields**, `bot.id` and `session.id`: a sender that read them would go on working. The bot is in the address already, and an answer that looks like the internal record invites the next field of that record to be sent along.
- **Only `{"ok": true}`**: the owner could not tell from the sender's log which session a delivery went to.

## Consequences

- A sender that read `session.id` from the answer has to read `sessionId`.
- `kaji bots connector add --help` says how to sign and what is answered, which nothing said before.

## Verification

`TestOrcaBotsEndToEnd` posts a signed event and holds the answer to these two fields.
