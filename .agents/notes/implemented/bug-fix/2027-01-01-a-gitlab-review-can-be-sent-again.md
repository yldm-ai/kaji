# Agent Note: A GitLab review can be sent again

Status: implemented

## Problem

GitHub and Gitea take a review with its comments in one request, so it is there whole or not at all. GitLab gets it in pieces: a discussion for each comment, a note for the summary and an approval. When one of them failed, the app kept the notes and the user sent the review again, which posted everything before the failure a second time. A comment on an unchanged line failed every time, because GitLab wants the number of such a line on both sides of the diff, and one in a renamed file needs the old path.

## Decision

- **What the user has on the merge request already is left out.** Before the first comment `SubmitReview` reads the discussions. A comment counts as posted when the same user wrote the same text on the same line of the same head commit, so the same remark on a later commit, or by another reviewer, is no obstacle.
- **The order is comments, approval, summary.** An approval can be asked for (`user_has_approved`), and GitLab refuses a second one. A summary has no line or commit that would tell a repeated one from a new one with the same words, so it goes last, where nothing after it can fail.
- **Positions come from GitLab's own diff** (`merge_requests/:iid/diffs`): the old path, and the old line for an unchanged line. An added line has none. A file that is listed without a diff, a rename or another mode counts as left out, also when GitLab does not flag it `collapsed` or `too_large`: its lines get no old number, since GitLab refuses an added line that has one.
- **Reviews stay on the new side**, as on GitHub: `ForgePRReviewComment` has no side, and the app leaves notes on removed lines out of a review.

## Alternatives considered

- **GitLab's draft notes with `bulk_publish`**: closest to GitHub, but publishing takes every draft of the user along, those begun on the website too, and a failure in the middle leaves drafts behind.
- **Remember in the daemon what a failed review posted**: needs no reading, but knows nothing after a restart, or when GitLab took a comment whose answer was lost.
- **Leave out a summary that is there already**: a second "LGTM" after new commits would vanish without a word.
- **Read the old line from the local checkout**: the commits of a merge request need not be there, and Git's diff can differ from GitLab's.

## Consequences

- A review with comments costs two more requests, and an approval one.
- A refused approval leaves no summary behind.
- A comment on an unchanged line of a file whose diff GitLab leaves out as too large still fails.

## Verification

- `packages/daemon/repo/git/forge_review_test.go`: `TestGitLabReviewSentAgainPostsWhatIsMissing` has a comment, the approval and the summary refused in turn, and `TestGitLabCommentPositions` comments on lines before, in and after hunks, in a renamed, a new and a too large file.
- Not run: a review on a real GitLab server.
