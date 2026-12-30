# Agent Note: A chat hears once that it waits, and a plain reply answers a question

Status: implemented

## Problem

A bot in Lark wrote "This waits for an answer in Kaji." again and again below one message. A session reports each time that it starts to wait, and a turn of a bot that asks before every tool does so for every call. A request that the chat may decide was remembered in `chats.asks`, but the notice for one that it may not decide was not. All chat services share this code.

A person who then simply wrote an answer was not heard either. Only `/answer` with the code reached the question, and every other message queued behind the turn that waited for it.

## Decision

- The notice is sent once per message of the chat. The claim stands in the store beside the one for the message itself, so a turn that goes on after a restart does not repeat it. A notice that could not be sent gives its claim back.
- When nobody may decide in the chat, the notice says where the owner can allow it.
- While a question waits, a message without a command is its answer, when a person writes it who may decide there, in the same conversation, without files and not forwarded as far as the service tells. It takes the path of `/answer`, with the same checks and the same row in the conversation.
- An approval still needs its code, and who may decide is unchanged. Both are decided in [Approve and answer questions in a chat](../feature/2026-12-28-approve-in-chats.md).

## Alternatives considered

- To limit the notice by time: a long turn would still repeat it, and a second message within the limit would hear nothing.
- To remember the notice in memory only: a restart would send it again.
- To take "yes" as an approval: a late word would count for the next command. A question that a chat shows is one whose answer lets the agent do no more, so there the risk is a wrong answer and not a command.
- To let everybody who may ask answer questions: the owner turns deciding on for each person, and this would go around it.

## Consequences

- A permitted person who writes about something else while a question waits answers the question with it. `/stop` and `/new` work as before.
- Who may not decide still has their message queued until the turn goes on.

## Verification

- `packages/daemon/automation/bots/chat_waits_test.go` runs a bot against the local server that answers as Lark: four requests in one turn for each of two messages, one message delivered twice, a question answered in plain words, and a "yes" that approves nothing.
- No account of a chat service was used.
