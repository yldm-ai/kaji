# Agent Note: A side chat knows more of the conversation

Status: implemented

## Problem

A side chat started with 8,000 characters of the main conversation, about 2,000 tokens. In a long session that is less than one turn, so a question about the turn before was answered from memory of nothing or after a detour with a tool.

## Decision

- `SideChatContextMaxChars` is 32,000, about 8,000 tokens. The text is built as before: the newest part, the state of the plan, and a mark for what is left out.
- The hint to `get_session_activity` stays, for what the main session does after the side chat began.

## Alternatives considered

- Send the newest part anew with each question, as alma does with up to 60,000 characters: the side chat is a session of its own here, whose history keeps what it was given, so each question would add the same text again.

## Consequences

- The first question of a side chat costs some thousand tokens more.

## Verification

- `TestSideChatSeedsBoundedContextAndSendsPrompt` in `packages/daemon/session`.
