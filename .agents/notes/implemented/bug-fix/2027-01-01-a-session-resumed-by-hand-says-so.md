# Agent Note: A session resumed by hand says so

Status: implemented

## Problem

A session that stopped at a usage limit goes on at the reset, or at once when somebody presses "Resume now". Both left the same row in the conversation, "Usage restored, continued automatically", which is wrong for the second: the user did it, and the usage may not be restored at all.

## Decision

- `TimelineItem.ByUser` marks the row of a session that somebody resumed. The daemon sets it, since only it knows which of the two started the turn, and every client reads the row from its timeline.
- The source of the prompt says it too (`SessionNotificationResumeNow`), so the row and the prompt cannot disagree.
- The two rows are worded apart in the app, on the phone and in the command line.

## Alternatives considered

- **Another kind of row**: an older app draws no row for a kind that it does not know, so the conversation would go on without a word.
- **Remember the press in the app**: the other devices, and the same one after a restart, would still tell the wrong story.

## Consequences

- The field is optional. An older daemon never sends it and an older app ignores it, and both then show the former sentence.
- Rows written before keep it as well.

## Verification

`usage_limit_test.go` in `packages/daemon/agents/session` resumes a session both ways, `narrow_rows_test.go` in `apps/internal/ui/workspace` draws both rows, and `TestKajiUsageLimitAutoResumeBanner` presses the button.
