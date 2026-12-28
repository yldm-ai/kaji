# Agent Note: Pictures of files come in the size a conversation shows

Status: implemented

## Problem

A reply can name a picture by its path, and a message can have one from the workspace attached. The app read these files whole, although a conversation shows them at most 240 points high. On a phone away from home a screenshot of three megabytes is a long wait. Pictures that tools return already had small copies.

## Decision

- The download of a file takes the longest side that is asked for (`FileBeginMeta.MaxSide`), as that of a tool's picture did. The host scales with the same code (`providers.ScalePicture`), upright and without the camera's notes.
- **What cannot be scaled comes as it is**: an SVG, an unknown format, a broken file, and a GIF, animated WebP or animated PNG, which would stop moving. Nothing that showed before can fail now.
- A conversation asks for 1600 pixels, which fills 240 points on dense screens also for a wide picture. The viewer reads the file itself, so zooming and saving see the original.
- One picture at a time is scaled, since a conversation asks for all of its pictures at once and an open photo takes hundreds of megabytes.

## Alternatives considered

- **A server feature to ask first**: a host that does not know the field sends the whole file, which is what happened before, so nothing has to be asked.
- **Keeping the small copies on disk**: scaling takes a fraction of a second, and the copies would need cleaning up.
- **Only for phones**: a desktop connected to a remote computer waits just as long, and shows the picture no larger.

## Consequences

- An older host still sends the whole file.
- A picture attached in the composer opens in the viewer by reading its file again instead of showing the copy it already has.

## Verification

`TestFilePictureDownload`, `TestScalePictureKeepsPhotosUpright`, `TestMovingPicture`.
