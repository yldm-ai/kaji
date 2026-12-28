# Agent Note: The Review pane starts on the first file

Status: implemented

## Problem

Two reads answer when the Review pane opens: the live subscription and the refresh of the workspace. Only the refresh selected the first file, and only while its request still matched the scope of the pane. When the live diff came first, J selected the first file instead of the second. On a busy machine `TestKajiReviewCommentColumn` failed for this reason.

## Decision

`DiffReviewState.Show` (`apps/kaji/internal/state/turn_diff.go`), through which both answers pass, selects the first file when none is selected.

## Alternatives considered

- **Let the scenario wait until a file is selected**: the refresh does not select one after the pane has changed its scope, so the scenario could wait for ever, and the user would still see J do two different things.

## Verification

- `TestTheFirstAnswerSelectsTheFirstFile` in `apps/kaji/internal/state/turn_diff_test.go`, `TestKajiReviewCommentColumn`.
