# Agent Note: Change the model and go back to a conversation in a chat

Status: implemented

## Problem

In a chat, `/new` was a one-way street: the conversation before stayed in Kaji, but the chat could not go back to it. The model of the bot could only be changed in Kaji, for every chat at once.

## Decision

- `/threads` lists up to ten conversations of this chat, the newest first, each with a number, its first words and the day it began. `/continue 2` goes back to one, `/continue` alone to the last one before. A number stays with its conversation, because they are counted from the first one on. The list holds only what was asked in the same chat, topic or thread.
- A session keeps the conversation it belonged to in the label `kaji.bot_chat_past` and its first words in `kaji.bot_chat_topic`. `/continue` moves `kaji.bot_chat` to it, so everything that looks for the session of a chat works as before.
- A conversation that goes on takes the permission mode and the provider that the bot has now. A mode that the owner narrowed meanwhile does not come back with an old conversation.
- `/model` lists the models of the bot's provider, and with a part of a name changes to that one. A name that fits several lists these. The running conversation goes on with the new model, and so do the later ones of this chat. It holds until the owner changes the provider or the model of the bot.
- Only a person whom the owner named under Who can ask may change the model, or a chat that the owner named for a plugin. The rule for everybody in a chat lets people ask, not choose what their questions cost.
- What is set for a chat is saved beside the note of who wrote there last, and stays when that note is renewed.

## Alternatives considered

- Buttons under the message: each service has its own kind, while words work the same in all of them, also in those of plugins.
- The title of the session as the name in the list: all sessions of a bot have the same one.
- Changing the model of the bot itself: one chat would decide for all others.

## Consequences

- Conversations from before this change that already ended with `/new` are not listed. The running one is, under the title of its session.
- `/continue` followed by more than one word is a message for the bot, as before.

## Verification

- `packages/daemon/automation/bots/chat_commands_test.go` writes to a bot through the local server that answers as Telegram: the list of models, one name that fits and several, the next conversation, a change by the owner, the rule for everybody, going back and forth between conversations, an archived one, one of another person, and one from when the bot could do more.
