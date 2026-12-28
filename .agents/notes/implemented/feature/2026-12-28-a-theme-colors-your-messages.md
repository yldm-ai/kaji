# Agent Note: A theme colors your messages

Status: implemented

## Problem

The bubble of what the user wrote was a mix of the accent color and the page, fixed in the code. A plugin's theme could change it only by changing the accent, and with it every button.

## Decision

- A theme may name two more roles: `message`, the bubble, and `messageText`, its text. Without `message` everything stays as it was.
- The colors are settled when the theme is built. A translucent bubble is laid over the page, so what is checked is what shows. `messageText` moves toward black or white until it has the contrast of 4.5 that the other text has. When a theme names none, its own text is taken if it is readable there, and otherwise black or white. `messageText` without `message` is left out.
- The buttons of what a message carries stand on the bubble, not on the page. They get the same theme with the bubble as its ground, made once with the theme and set for that part of the page.
- The bubble holds in every place that shows what the user wrote: the conversation, side chats, the quick question, the chat with a bot, the phone and the picture of a conversation. Each keeps its own mix when the theme says nothing.
- The side chat and the quick question drew the same bubble twice. They share `SentBubble` now, which can take the theme's colors; NSGo's `chat.Bubble` has fixed ones.

## Alternatives considered

- A setting for the user to pick the color: one more setting for something few change, and it would not follow the theme.
- Refusing a theme whose text is hard to read: the plugin's author would see an error, and its users nothing at all.

## Consequences

- A theme's colors for the text can come out darker or lighter than its author wrote them.
- The bubble in Kaji's side chat no longer follows changes that NSGo makes to its own.
- Kaji's built-in schemes name no bubble and look as before.

## Verification

`TestThemeSetsTheUsersBubble`, `TestBubbleWithoutAWordOfTheTheme` and `TestThemeSetsTheBubbleOnThePhone`; the scenario of plugins applies a theme that names a bubble.
