# Agent Note: A replaced upload leaves no draft

Status: implemented

## Problem

`kaji rollout` uploads a release into a draft and publishes it when all files are there. GitHub answered one file of 0.2.2.130 with a 503. The upload was to be tried again, but 0.2.2.131 was ready first and took its place, so nothing came back to the draft of 0.2.2.130. The next upload removed only a draft of its own tag.

## Decision

- **After a version is published, the drafts of older versions are removed.** This goes for drafts whose notes start with the mark of a rollout. A draft without it, a published release, and a draft of the same or a newer version stay.
- **A draft that cannot be removed is logged and nothing more.** The version is out by then, and the next one tries again.
- **A file that GitHub answers with a 5xx is sent a second time after 5 seconds.** An unfinished file that the first try left is removed before, because it holds the name. A second fault ends the upload as before, and the whole of it is repeated later.

## Alternatives considered

- **Go on with the draft of the replaced version**: only the newest version is of use to anybody.
- **Remove the drafts before the upload**: a failed removal would then have to be told apart from a failed release.

## Consequences

- An older version that a second computer is just uploading as a rollout loses its draft when a newer one comes out, and that upload fails. One computer publishes the releases, one after the other, so this does not happen today.
- A draft that somebody makes by hand is safe as long as its notes do not start with the mark.

## Verification

- `TestAReplacedUploadIsRemoved` breaks off the upload of one version, publishes the next, and looks at which of nine releases and drafts are left, also when one cannot be removed.
- `TestAFileIsSentAgainAfterAFault` has one file fail once and then twice, with an unfinished file left behind each time.
