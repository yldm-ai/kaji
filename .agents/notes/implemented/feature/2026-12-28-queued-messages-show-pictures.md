# Agent Note: Queued messages show their pictures

Status: implemented

## Problem

A queued message listed its attachments by file name. Pictures from the clipboard are all called alike, so the queue did not tell which message carried which picture.

## Decision

`workspace.MessagePictures` shows the first four pictures of a message as thumbnails, with the count of the rest, and opens the viewer on the pressed one with the others beside it. The queue drawer and the phone's pending bubble both use it, and `WaitingText` leaves out of the text the names of pictures that already show, unless a message has nothing else to say. The screen reader's label of a row keeps every name.

## Alternatives considered

- Every picture of a message: a row of the queue has one line, and a message can carry twenty.
- Thumbnails without the viewer: at this size they tell two pictures apart but do not show what is on them.

## Consequences

A picture is taken from the message, or read from the folder of its session as in the conversation. One that cannot be read shows as an icon, and its name is in the label of the row.
