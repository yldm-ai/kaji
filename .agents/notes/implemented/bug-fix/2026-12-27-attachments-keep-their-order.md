# Agent Note: Attachments keep the order they were attached in

Status: implemented

## Problem

A file attached in a composer is uploaded in the background and joined the draft when it had arrived. With several files at once, the smallest or luckiest one came first, so "the second picture" in a prompt could be another one for the agent than for its author, and the first chip was not the file that was attached first.

Two scenarios met this on a busy computer. They also went on while a file was still on its way, because the chip of an upload carries the name too.

## Decision

- A file that arrived stays in the list of uploads until the ones attached to the same composer before it have arrived, failed or been removed. Then they join the draft together, in their order.
- A failed file holds none back. Sent again, it joins at the end.
- The scenarios wait until no upload is left before they send or remove something.

## Alternatives considered

- Joining at once and sorting afterwards: a draft's attachments have no mark of when they were attached, and the user may already have removed or marked up one of them.
- Uploading one file after another: it would make several large files slower for the sake of the order alone.

## Consequences

- A small file attached after a large one shows as on its way until the large one is there. The message had to wait for both before, too.

## Verification

- `TestAttachmentsKeepTheOrderTheyWereAttachedIn` in `internal/state`.
- `TestKajiAttachmentsSentAlone` and `TestKajiComposerPictures`.
