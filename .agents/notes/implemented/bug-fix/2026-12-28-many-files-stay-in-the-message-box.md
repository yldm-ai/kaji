# Agent Note: Many files stay in the message box

Status: implemented

## Problem

On the desktop, the chips of the files of a message lay side by side in one line that ran out of the message box, so the newest file could not be seen or removed. The warning about a model that cannot see pictures had put the row of files into a view of its own. The message box places that view in a wrapping row, where a view without a width is as wide as its content, and the row of files takes the whole width of that view.

## Decision

- **The view takes the width of the message box.** The row of files then wraps and scrolls inside it, as it did before the warning.
- **The test of the pictures after a reconnect waits for the requests of the app.** The app sends them from goroutines, and on a loaded computer the request that the test makes itself was answered before them.

## Alternatives considered

- **Place the warning outside the row of files, beside it in the message box**: the message box takes one node for the attachments, so there would be the same view around both.

## Consequences

- The message box of the phone and the tablet has a column in this place and one line of files that scrolls sideways. It did not have the fault and stays as it is.

## Verification

`TestManyAttachmentsKeepTheirPlace` puts thirty files into the message box at 280 and 900 points: it fails without the width and passes with it. It and `TestConversationReadsItsPicturesOnceTheHostIsBack` passed twenty times in a row. The composer of the phone and the tablet kept thirty files inside its window at 320, 390 and 1024 points.
