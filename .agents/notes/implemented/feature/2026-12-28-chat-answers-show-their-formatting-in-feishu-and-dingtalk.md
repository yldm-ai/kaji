# Agent Note: Chat answers show their formatting in Feishu, Lark and DingTalk

Status: implemented

## Problem

Bots answer in Telegram and Discord with headings, lists and tables. In Feishu, Lark and DingTalk the same answer arrived as raw Markdown, full of stars and pipes.

## Decision

- **Feishu and Lark** get an answer as a message of the kind `post` with one `md` element, which their documentation names for Markdown: CommonMark with tables, task lists and struck words.
- **DingTalk** gets a `markdown` message, or `sampleMarkdown` when the address for answers has expired. Its documentation names headings, bold and slanted words, links, lists, quotes and line breaks, and nothing else. A part of an answer with a block of code, a table, struck words or a word of code with signs in it goes as plain text, because a star that disappears makes another command of it. The first words are the title, which stands in the list of conversations.
- **Pictures, HTML and links that are no web address are never sent as formatting.** They would let an answer load a picture, call a person, or send a message in the name of whoever presses a link. A part with one goes as plain text, as before. In Feishu a mention is broken up first, as in plain messages.
- **When the service refuses the formatting, the part goes out again as plain text.**
- **What Kaji writes itself is not formatted.** `Send` leaves text as it is, and only an answer of an agent, a message that a bot writes first and the answer of a schedule go through `SendAnswer`. A request for approval therefore still shows letter by letter what is asked for. The rule that leaves requests with links, mentions or bold letters to Kaji held for Feishu and now holds for Lark as well, which shows plain messages the same way.
- The instructions of the session name what the chat shows.

## Alternatives considered

- **Cards** (`interactive`): they show the same Markdown, but are a larger format with a version of its own and look like a form.
- **Building the elements of a `post` one by one**, as for Telegram: it has none for headings, lists and tables.
- **Turning tables and code into something DingTalk names**: letters of one width are what makes them readable, and there is no way to ask for them.

## Consequences

- Slack and Matrix are no chat services of Kaji: Slack is one of the webhooks, and a chat plugin gets the text as it is and formats it itself.
- Older apps of Feishu show parts of the Markdown as plain words, as its documentation says.

## Verification

- `TestAsMarkdown`, `TestFeishuShowsFormatting`, `TestDingTalkShowsFormatting` and `TestFeishuShowsWhatItIs`, against local servers that answer as the services do.
- No account of the services was used, so how their apps draw the messages was not looked at.
