# Agent Note: A chat can stop what it set going

Status: implemented

## Problem

A bot in Telegram, Discord, Feishu, Lark, DingTalk or a plugin's chat knew `/start` and `/new` only. Whoever sent it on a wrong way from outside had to wait until it was done, or find a computer with Kaji. `/new` did not help: the old session went on and still answered.

## Decision

- **`/stop` ends all work the conversation set going**: the turn, what the session started, and a wait for a usage limit. It stops the session as Stop in Kaji does, so nothing of it begins again by itself.
- **Messages of the chat that wait behind the turn are dropped.** Somebody who says stop does not want the next answer either. Messages the owner queued in Kaji stay there and wait.
- **It reaches a session from before `/new`** as long as that one owes the conversation an answer.
- **One answer**: "Stopped." or "Nothing is running." The end of the turn is not reported to the chat as well.
- **Whoever may ask may stop**, but only what belongs to the same conversation: a private chat, a group's topic or a thread. In a group this includes what somebody else asked there, as everybody there reads the same conversation.
- **`/help` lists the commands** from `chatCommands`, and `/start` says the same.

## Alternatives considered

- **Stopping only the turn**: what the session started would go on and wake it again with its results.
- **Keeping the waiting messages**: the next question would first be followed by answers to the old ones.

## Consequences

- A turn the owner began in Kaji in the session of a chat can be stopped from that chat too.

## Verification

`TestTelegramStop` stops a turn with a message behind it, asks again, stops a session from before `/new`, and checks that another chat's `/stop` reaches nothing.
