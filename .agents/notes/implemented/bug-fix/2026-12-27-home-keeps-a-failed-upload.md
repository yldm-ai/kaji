# Agent Note: Home keeps a failed upload

Status: implemented

## Problem

A file attached to a new task on Home vanished when its upload failed, with the error in a toast. The user had to find the file or take the screenshot once more, or sent the task without noticing. Home also showed a file on its way only as "…". A conversation keeps such a file with a button to send it again.

## Decision

- Home and the conversations share the upload: the file stays in the draft under its name until it arrived, was sent again or was removed. Sending waits for it and says what for.
- The desktop shows the same chips in both places. The phone's Home shows it as a line like the attached files.
- A file belongs to the draft of its project and computer, so it does not show in another one.

## Alternatives considered

- Reporting the failure in a toast and dropping the file, as before: the task starts without the file, and the user has to find it again.

## Consequences

- A task with a file that did not arrive waits until the file is sent again or removed.

## Verification

- `TestHomeKeepsAFileThatDidNotArrive` in the app's state, and the existing upload tests of the conversations.
