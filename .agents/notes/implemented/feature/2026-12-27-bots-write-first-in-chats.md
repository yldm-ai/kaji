# Agent Note: Bots write first in chats that may ask them

Status: implemented

## Problem

A bot in Telegram, Discord, Feishu, Lark, DingTalk or the chat of a plugin only answered. A report that a schedule makes every morning, or a message such as "the build is done", could not reach the chat where the person reads.

## Decision

- **Only chats that may ask.** The daemon notes a chat when somebody writes there whom Who Can Ask allows: its ID, who wrote, and the name. Before each message it checks once more that this person may still ask and that the connector is on. A chat of a plugin is known as soon as it is allowed, because the rule names the chat itself.
- **One address** names a chat everywhere: the connector and the ID in the service.
- **Schedules** have `deliverTo`. The answer of a finished run goes there as text, with the files it links in `outbox/`, the way answers do already. The run is told that people outside read it. A failed run is not sent, since its owner hears of it in Kaji, and a silent run writes only when it had something to tell. What did not arrive stands at the run.
- **Commands**: `kaji bot chats` lists the chats, `kaji bot write` sends text and files, `kaji schedule create --deliver-to` sets the chat. The skill for sessions names them.
- Saved secrets are masked in text, and a text file that holds one stays here. A chat gets at most as many messages a minute as it may send.
- **A long text goes in parts.** A part that fails for a passing reason is sent again by itself. When one fails for good, the rest is not sent and the error says how many parts of how many arrived, because whoever sends the text again repeats those. The same goes for a file that fails after its text.
- An app or command line that does not know `deliverTo` keeps it when it edits a schedule. The word `none` removes it.

## Alternatives considered

- **A tool for the sessions of bots**: people outside write to these sessions, and what they write could make a bot send something to somebody else. A command goes through the approvals of the session, and a schedule is set up by its owner.
- **Any chat ID**: a typing mistake would send a report to strangers.
- **Finding the chat from the rules alone**: a rule holds a person, and in most services a chat has another ID, which is known only once they wrote.
- **Going on from the failed part when the command is run again**: the daemon would have to keep what it sent to whom, and a person may have shortened the text because of the refusal.

## Consequences

- Somebody who was allowed long ago has to write once more before their chat is listed.
- Feishu topics and threads of plugins get the message in the chat itself. Telegram topics keep their own address.
- In a group everybody reads what is sent, also those who may not ask.
- If the daemon ends between sending an answer and saving the end of the run, the answer is sent twice.

## Verification required

- `TestBotWritesFirstOnlyWhereItMay`, `TestBotWritesFirstInAGroup` and `TestBotWritesFirstInAPluginChat` in `packages/daemon/automation/bots`, against a local server that answers like Telegram.
- `TestAMessageThatArrivedInPartSaysSo` in `packages/daemon/automation/bots`, and `TestAFailedPartSaysHowManyArrived` and `TestABusyServiceGetsOnlyTheFailedPartAgain` in `packages/daemon/automation/chatapp`, against local servers for Telegram, Feishu, DingTalk and Discord.
- `TestScheduleDeliversItsAnswer` in `packages/daemon/automation/schedule`, `TestBotPluginConnector` in `apps/cli`.
- `TestKajiPluginChats` picks the chat in the form of a schedule and runs it.
- No real chat service was used. Sending first in Discord, Feishu, Lark and DingTalk is only covered as far as an answer uses the same calls.
