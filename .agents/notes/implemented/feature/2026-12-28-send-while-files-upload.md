# Agent Note: A message waits for its files

Status: implemented

## Problem

While a file was uploading, sending did nothing but say so. With a large file or a slow connection the user had to stay and press Return again.

## Decision

Sending with uploads under way hands the text and its attachments to a held message (`state/held_send.go`), and the message box is empty for the next thought. The held message keeps the session, the model settings and the client message ID of the moment it was sent. It goes out exactly once when the last file has arrived, also when another session or host is on show by then. When a file fails, or the user takes it back, text and attachments return to the box, or to the stash when the box has text again.

One message for each session can wait. A second one stays in the box and the app says that the first goes before it, so that the order is kept. The held text is stored like a draft; after a restart, when the files are no longer on their way, it returns to the box instead of being sent.

The desktop composer and the phone's show the held message above the message box with one action, to take it back.

## Alternatives considered

- Send the text at once and the files after it: the agent starts without what the text is about.
- Hold it in the host's queue: the host does not know the files yet, and an app that quits would leave an entry nobody completes.

## Consequences

A dispatch from Home, a message sent later, the stash and picks from the browser still ask to wait for uploads. When a second window of the app opens in the seconds of an upload, it can show the held text in its own message box.
