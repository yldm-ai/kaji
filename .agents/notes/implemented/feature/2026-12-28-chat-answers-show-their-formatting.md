# Agent Note: Answers in Telegram and Discord show their formatting

Status: implemented

## Problem

Agents write Markdown. Telegram showed it as it was written, with `##`, `**` and tables of bars. Discord shows Markdown itself, but has no tables and no headings below the third level, and a code block that was cut at the length of a message lost its end in one message and its beginning in the next.

## Decision

- An answer with Markdown goes to Telegram through `sendRichMessage`, as blocks that Kaji builds from what goldmark reads: headings, code with its language, tables, lists with check boxes, quotes, lines and links. An answer without any goes through `sendMessage` as before.
- Telegram gets blocks and not the Markdown itself, although it would take it. Its Markdown can hold HTML, buttons, mentions of people and pictures that Telegram loads from an address, and reads `$` as the start of a formula. In blocks, a picture and a link that is not `http` or `https` stay words with the address behind them, and HTML stays text.
- When Telegram refuses a message with formatting, that part goes out again as plain text. This also covers its limits of 500 blocks, 16 levels and 20 columns. One message holds up to 16000 characters of an answer.
- For Discord, tables become code blocks with even columns, measured with the widths of Chinese and Japanese letters, and headings of the fourth to sixth level become the third. Everything else already looks right there.
- A code block that is cut is closed in its message and opened again in the next one, with its language. The next message also keeps the indentation of its first line.
- The instructions of the session say whether the chat shows Markdown, so that an agent does not write around it, and that tables should be narrow.

## Alternatives considered

- `sendMessage` with entities: works in the oldest apps, but knows neither headings nor tables.
- The Markdown or HTML of rich messages: less code, but the answer would decide what Telegram loads and whom it calls.
- Tables as pictures: cannot be copied or read aloud.

## Consequences

- `github.com/mattn/go-runewidth` v0.0.31 (MIT), which other dependencies already brought along, is used directly.
- Rich messages came to the Bot API in 2026. What an older Telegram app shows for such an answer was not tried, and Telegram does not tell a bot which app reads it.
- A table inside a list or a quote stays as it was written in Discord.
- This replaces "Answers are plain text" in the note about Telegram and Discord for these two services. Feishu, Lark and DingTalk followed in [a note of their own](2026-12-28-chat-answers-show-their-formatting-in-feishu-and-dingtalk.md); plugins still get plain text.

## Verification

- `packages/daemon/automation/chatapp/markdown_test.go` compares the blocks for Telegram and the text for Discord, among them pictures, mentions and buttons that must stay words, and a long code block cut into parts.
- `TestTelegramShowsFormatting` asks a bot in a group against the local server that answers as Telegram, and once more while that server refuses formatting.
- No account of either service was used, so how the apps draw the messages was not looked at.
