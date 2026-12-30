# Agent Note: A side chat knows more of the conversation

Status: implemented

## Problem

A side chat started with 8,000 characters of the main conversation, about 2,000 tokens. In a long session that is less than one turn, so a question about the turn before was answered from memory of nothing or after a detour with a tool.

It also could not be asked about a passage without copying it by hand, and on the phone it started only by typing `/side`.

## Decision

- `SideChatContextMaxChars` is 32,000, about 8,000 tokens. The text is built as before: the newest part, the state of the plan, and a mark for what is left out.
- The hint to `get_session_activity` stays, for what the main session does after the side chat began.
- Text selected in a reply offers "Ask in side chat" beside Quote. The side chat opens with the passage quoted in its field and sends nothing by itself (`AppState.AskAboutInSideChat`). On the phone the sheet for selecting text has the same button, and a reply's menu opens a side chat as `/side` does, with the draft as its question.
- A message to a side chat takes files on the desktop: a button, a paste or a drop. They wait where the files for answers to questions wait, under a key of the side chat. On the phone the main view, one press away, has the whole message box.

## Alternatives considered

- Send the newest part anew with each question, as alma does with up to 60,000 characters: the side chat is a session of its own here, whose history keeps what it was given, so each question would add the same text again.

## Consequences

- The first question of a side chat costs some thousand tokens more.

## Verification

- `TestASideChatOpensWithTheSelectionQuoted` in `internal/state`, `TestASideChatMessageCarriesItsFiles` there too, and `TestKajiSideChats` asks about a selection.
- `TestSideChatSeedsBoundedContextAndSendsPrompt` in `packages/daemon/agents/session`.
