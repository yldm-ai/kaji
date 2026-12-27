# Agent Note: An archived conversation can be deleted

Status: implemented

## Problem

The app could archive a conversation but not remove it. `kaji delete` did, which a phone does not have and few look for.

## Decision

- The bar over an archived conversation has Delete beside Restore, on a phone under its "more" button. A question names the conversation and says what goes (messages, checkpoints, pictures, its side chats) and what stays (the files it changed).
- Only an archived conversation has it. Archiving is the everyday way to put one away and can be undone; deleting is the second step for what must not be kept.
- It is the daemon's existing request, so it works with daemons of older versions.

## Alternatives considered

- **Delete in the menu of every session**: one wrong row in a menu would cost a conversation that nothing brings back.
- **An undo in place of the question**: the daemon would have to keep what the user asked it to remove.

## Consequences

- What the agent's own program keeps of the conversation, such as the transcripts of Claude Code, is not Kaji's and stays.

## Verification

The scenario `TestKajiArchivedConversations` cancels the question once, then deletes, and checks that the daemon no longer lists the conversation.
