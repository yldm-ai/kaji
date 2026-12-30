# Agent Note: A note of a bot says when it was taken down

Status: implemented

## Problem

A bot adds what it should remember to `MEMORY.md`, a group to `SHARED_MEMORY.md`, one line at a time. The line said nothing about when. "The release is next Friday" was still there a month later, and every session of the bot read it as news. The list of topic files had no dates either.

## Decision

- An added note ends with `(noted 2026-12-28)`, the day on the clock of the computer that keeps the memory. After a note of several lines it stands on a line of its own, since the last line may close a table or a code block.
- The same note said again stays in its place and gets the new day. Before, it was dropped, which would have kept a "tomorrow" on its first day.
- The prompt of a bot and of a group explains the day in one sentence, only when a note has one. The list of topic files says when each was written.

## Alternatives considered

- **Keep the times beside the file, not in it**: the owner edits the file by hand and in the app, and notes and times would drift apart.
- **Turn "tomorrow" into a date when the note is written**: the bot can do that itself. A daemon that rewrites sentences in any language would get some of them wrong.
- **List the messages a note comes from**: that is for looking things up. The model needs the day, and the list grows with every note.

## Consequences

- Notes from before this change have no day until they are said again.
- The owner sees the day in the memory editor and can change or remove it.
- A bot that replaces the whole file is asked to keep the days, and nothing makes it.

## Verification

`TestNotesSayWhenTheyWereTakenDown` and `TestPromptSaysFromWhichDayNotesCount` in `packages/daemon/automation/bots`.
