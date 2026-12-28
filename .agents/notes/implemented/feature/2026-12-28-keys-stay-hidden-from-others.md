# Agent Note: Keys stay hidden from other people

Status: implemented

## Problem

An agent prints access keys now and then: a dump of the environment, a settings file, the answer of a service. An exported conversation and what a bot writes already leave the keys out. A person who was given a link that only allows watching saw them in the conversation, on the phone and in the app, and a text file that a bot sent carried them into the chat app.

## Decision

- **The daemon masks for clients that only read.** A client with the right to read workspaces and without the right to change them gets conversations, titles, requests and tool calls through `protocol.MaskKeys`. The daemon does it, so it holds for every app, old or new, and the key never leaves the computer.
- **A key that is still being written is held back.** While an answer or the output of a command grows, the end of the text that may become a key waits until it can be masked or turns out to be a word. The parts then add up to the same text as the finished message.
- **Text files that a bot sends are masked** as its messages are, in answers and in messages it writes first. A file with a secret saved in Kaji is still not sent at all.
- **The owner sees the text as it is**, and so does everybody who may write in the workspace. They can read the same key from the disk or ask the agent for it, so masking would protect nothing. They also need to see which key showed up, to replace it, and a wrong match would hide a part of their own work.

## Alternatives considered

- **Masking in the app**: the key would already be on the other person's device, and an older app would show it.
- **Masking in the stored timeline**: the text would be lost for good, also for the owner.
- **Masking files, diffs and terminals for readers**: a reader opens these on purpose, clients count on their length, and a terminal is a stream of bytes with control codes in which a key can be split anywhere. Who must not see the files of a workspace should not get a link to it.

## Consequences

- A key of a service whose keys have no known beginning passes, and so does a password.
- Documents and archives that a bot sends are not looked into.
- Readers cost the daemon a search through each message sent to them; the frame for everybody else is built once as before.

## Verification

`TestMaskGrowingText`, `TestViewersSeeKeysMasked`, `TestReaderEventHoldsAKeyBack`, `TestOnlyConversationsAreMasked`, `TestTelegramSendsFiles` and `TestBotWritesFirstOnlyWhereItMay`.
