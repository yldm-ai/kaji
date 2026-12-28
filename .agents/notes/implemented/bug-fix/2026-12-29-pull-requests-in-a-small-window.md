# Agent Note: Pull requests in a small window

Status: implemented

## Problem

In the smallest window of Kaji Desktop the list of the Pull Requests page had 236 points. Its four filters with their numbers need more than that, so names and numbers ran into each other. The title and the line of totals shared their row with two buttons and were cut after a few letters. Beside the green "Approved" stood "Not reviewed yet" while the reviews were read, when they could not be read, and when the forge gave a verdict without a review that says so.

## Decision

- **The list has at least 240 points, and its filters show their numbers from 310 points on.** 240 points hold the four names in English, Japanese and Chinese, and leave the change request wide enough for two buttons in a row. The line under the title gives the same numbers at every width.
- **The totals have a line of their own under the title and the buttons.** Title and totals may take a second line instead of being cut.
- **"Not reviewed yet" needs a read timeline and no verdict.** While the reviews load there is a spinner, and a failure has its own message, so neither claims anything about the reviews.

## Alternatives considered

- **Letting the filters wrap to a second line**: it keeps the numbers, but takes a line away from the list in the window that has the fewest of them.
- **A wider list that keeps the numbers**: at 264 points the buttons under the change request already take a fourth row.
- **Scrolling the filters sideways**: the last filter would be out of sight without a hint.

## Consequences

- The change request itself has 4 points less in the smallest window.
- A translation with longer names than the Japanese ones needs a look at the smallest window.

## Verification

`TestKajiDesktopPullsNarrow` compares the names of the filters in the smallest window with those of a wide one, and `TestKajiDesktopPullRequests` reads the line beside the verdict for an approved and an unreviewed change request.
