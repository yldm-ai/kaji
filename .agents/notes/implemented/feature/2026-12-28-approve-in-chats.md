# Agent Note: Approve and answer questions in a chat

Status: implemented

## Problem

When a session of a bot asked for approval, the chat only said that this waits in Kaji. Whoever asked on the way was stuck until somebody sat at the computer. But a chat is outside of Kaji: names change, groups have many members, and an approval runs a command on the owner's computer.

## Decision

- It is off. The owner turns it on for one person at a time, under Who can ask or with `kaji bots access add --can-approve`. Only a rule with the ID that the chat service gave the person can have it, never a name, the rule for everybody, or a chat of a plugin, since Kaji cannot check who writes there. The daemon refuses such a rule, and asks again at each answer whether the rule is still there.
- The message shows exactly what would be allowed: the command, or every field of the change with its whole value, and never only the title or description that the agent gave. What is longer than 1500 characters, has letters that hide or turn the text around, or would end the block of code is not shown and has to be decided in Kaji.
- Each request has a code of four letters. `/approve K7QP` allows it once and `/deny K7QP` refuses it. The code counts for this request, in this chat, topic or thread. It ends with the first answer, with the turn, and when the request was decided in Kaji. Several requests are shown one after another, each with its own code.
- A chat cannot give more than one approval at a time. Always allow, another mode, a plan, which changes the mode, and leave to use an app, which holds for the session, are left to Kaji.
- Questions are answered with `/answer K7QP 2` or in own words, one after another. A plain message of a permitted person answers it too (see [A chat hears once that it waits](../bug-fix/2026-12-29-a-chat-hears-once-that-it-waits.md)). A question for a password is left to Kaji.
- In a group everybody sees the request, but only the permitted person's answer counts. Others hear that they cannot decide, whether or not something waits.
- Every answer is a row in the conversation: who, with the ID, in which service, what it was about and what the answer was. It is written in the language of the app, and older apps show it in English.

## Alternatives considered

- Buttons under the message: each service has its own, Telegram and Discord report them in another way than messages, and a button is pressed by mistake more easily than a code is typed.
- A setting for the whole bot: everybody who may ask could then approve what they asked for.
- Yes and no without a code: an answer that comes late would count for the next request.

## Consequences

- `BotAccessRule.mayDecide` and `TimelineItem.chatAnswer` are new in the protocol. An older daemon drops the first, so nobody can decide there.
- Whoever has the phone or the account of the permitted person can approve what the bot asks for. The switch stands beside the person for this reason, and is not part of allowing somebody to ask.

## Verification

- `packages/daemon/automation/bots/chat_approvals_test.go` lets a real session ask through the local server that answers as Telegram: two requests one after another, the person who asked but may not decide, a wrong code, a code from another chat, a code used twice, a stopped turn, requests that only Kaji decides, a bot without the switch, and three questions.
- No account of a chat service was used.
