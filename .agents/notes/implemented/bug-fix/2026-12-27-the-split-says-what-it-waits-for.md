# Agent Note: The split says what its session waits for

Status: implemented

## Problem

The split beside the chat can show a session of another workspace. When that session asked for a permission or a question, its turn stopped and nothing on the screen said why: the attention slot above the composer listed the waits of the selected workspace alone, and the daemon sends no notice about a session that is on screen, which the split's is. The request was only in reach through the other workspace.

## Decision

The attention slot covers the selected workspace, the session in the split and the sessions that one started, whatever their workspace. The card names the session that asks, as it does for the other sessions of the workspace, and is answered in the same place. It leaves the slot with the split.

## Alternatives considered

- **A slot of its own in the split**: a session of the same workspace already asks in the slot of the main chat, so its request would show twice or move with the workspace. The keys for the slot would also need to know which of the two they mean.
- **Send the notice although the session is on screen**: the user looks at the session already and would be sent away from it to answer.

## Consequences

The last answer in the split can make the slot offer the next workspace that waits, as the last answer of the workspace does.

## Verification

`TestAttentionSlotCoversTheSplit` in `apps/kaji/internal/state` and the last part of the scenario `TestKajiMultiSessionSplit`.
