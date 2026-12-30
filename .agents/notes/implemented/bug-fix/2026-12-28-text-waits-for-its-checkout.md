# Agent Note: Text waits for the checkout it is written about

Status: implemented

## Problem

The tools of a workspace share one place on the desktop, so a pane goes away when another tab opens. The title and text of a new pull request, a review of one, a reply to a review thread, a variable and its value, and the next message to a side chat were signals of their panes. They were lost with the pane, one reply took the place of another, and a request that the host refused late put its text into whatever was on screen by then. A review note on a line had a store of its own on the desktop, `DiffReviewState`, which forgot the note as soon as it was sent, whether or not the host took it.

## Decision

- `AppState.Kept` (`state.KeptTexts`) holds what is written about a checkout. `Kept.Of(field)` returns a `KeptText`, which stays the text of the checkout and host that were shown when it was taken. A field on screen asks for it again on each read; a request takes it once, so that a late refusal puts the text back where it was written. A field about one of several things names it: `thread-reply:<id>`, `pr-review:<number>`.
- The message to a side chat waits beside its files, among the answers to questions, under the side chat's ID (`SideChatText`).
- An edit to a pending review note keeps the save in progress. Its reply clears only the exact note that was sent. Moving the same words to another file keeps a draft for the new location.
- The desktop writes its review notes through `ReviewNotes.SaveDraft`, as the phone does. The note stays until the host has it, and keeps its ID, so saving it again does not write it twice.

## Alternatives considered

- Keeping every pane mounted: each one subscribes to live changes, terminals or web views, and would go on doing so out of sight.
- Storing the texts on disk, as the composer's drafts are: a variable's value may be a secret.

## Consequences

The texts end with the app. A new field for something a person writes in a pane takes its text from `Kept` and not from a signal of the pane.

## Verification

`TestReviewNoteMovesWhileSaving`, `TestReviewNoteStaysUntilTheHostHasIt`, `TestThreadRepliesStayApart`, `TestPullRequestTextsStayWithTheirCheckout`, `TestSideChatTextsStayApart` and `TestRefusedVariableGoesBackToItsWorkspace` in `ui/desktop/workspace`.
