# Agent Note: Gaps of the chat channels

Status: implemented

## Problem

A second look at the bots in Telegram, Discord, Feishu, Lark and DingTalk found that the words and the display name of somebody outside were not kept strictly apart from Kaji's own words in a prompt, that an allow list could take a user name for an ID, and that somebody taken off the list still received the answer to a question asked before. A connector also lost messages after it got the token of another Telegram bot, and kept its old connection when it changed from Feishu to Lark with the same app.

## Decision

- The text of somebody outside cannot end the block that marks it as not trusted, and a name from outside becomes one short line without brackets.
- An entry of digits only in an allow list is an ID; `@12345` names a user name.
- Who asked is kept in memory until the answer is sent, and the list is asked again then.
- Telegram counts the messages of a conversation from 1 for each bot, so a message is known by the bot and its number.
- A change of the service starts a new connection.

## Alternatives considered

- **A block with a random name for each turn, as for webhooks**: it leaves the text as it was written, but the block then looks different in every message of a conversation. Escaping is the smaller change and does the same.
- **Stop the running turn when somebody is taken off the list**: the work may be wanted by the owner, who sees it in Kaji.
- **Save who asked with the session**: it would also hold over a restart, for a case that needs a change of the list during a turn and a restart at the same time.

## Consequences

After an update a Telegram message that was received just before it and is sent again by Telegram counts as new once. An entry of digits only no longer matches a user name; none of the five services needs that.

## Verification required

`TestOutsideTextStaysInItsBlock`, `TestChatCallerWithTheNumberOfSomebodyElseAsName`, `TestTelegramNoAnswerOnceSomebodyMayNoLongerAsk`, `TestTelegramAnotherBotTakesOver` and `TestChatConnectorOfAnotherService`, all against servers in the test.
