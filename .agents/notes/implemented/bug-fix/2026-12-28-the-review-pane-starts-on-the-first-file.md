# Agent Note: The Review pane starts on the first file

Status: implemented

## Problem

Two reads answer when the Review pane opens: the live subscription and the refresh of the workspace. Only the refresh selected the first file, and only while its request still matched the scope of the pane. When the live diff came first, J selected the first file instead of the second. On a busy machine `TestKajiReviewCommentColumn` failed for this reason.

The selection also stayed on a file whose changes were gone, for example after a commit or in another scope. The pane then showed the first file without marking it in the tree, and J went to the first one instead of the second.

## Decision

`DiffReviewState.Show` (`apps/kaji/internal/state/turn_diff.go`), through which both answers pass, selects the first file when none is selected, and when the selected one was on screen before and is not in the answer. A file that was selected to open it, such as from the list of a turn's changes, has not been on screen yet and keeps its place until its diff comes.

## Alternatives considered

- **Let the scenario wait until a file is selected**: the refresh does not select one after the pane has changed its scope, so the scenario could wait for ever, and the user would still see J do two different things.

## Consequences

- After a change of the scope the pane marks the first file when the one read before has no changes there. Going back to the earlier scope does not bring the earlier file back.

## Verification

- `TestTheFirstAnswerSelectsTheFirstFile` in `apps/kaji/internal/state/turn_diff_test.go`, `TestKajiReviewCommentColumn`.
