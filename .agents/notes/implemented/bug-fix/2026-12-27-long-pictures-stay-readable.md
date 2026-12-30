# Agent Note: Long pictures stay readable

Status: implemented

## Problem

A picture attached to a message is scaled to fit 2000 by 2000 pixels, which models ask for. A screenshot of a whole page, 1280 by 12000 pixels, became a strip 213 pixels wide that no model can read. Claude Code opens the file itself and does the same.

## Decision

- A picture longer than 2048 pixels and more than 2.5 times as long as wide is cut along its long side into parts of at most 1536 by 1024 pixels. Each part repeats 64 pixels of the one before, so no line of text is lost at a seam.
- One picture makes at most eight parts. A longer one is scaled down until eight are enough, as each part costs the user tokens.
- The prompt says that the parts are one picture and in order.
- All agents get the parts. Claude Code gets them besides the name of the file.
- What the conversation shows and what is stored stays the one picture.

The measures follow alma (`desktop-native/internal/app/d1_image_slices.go`, MIT), which does this in the app; here it is in the daemon, so messages from the phone, the command line and the chat bots have it as well.

## Alternatives considered

- A higher limit for the long side: models scale such a picture down themselves.

## Consequences

- A long picture costs the tokens of up to eight pictures instead of one.
- A picture that needs more than eight parts is still scaled down, only less than before.

## Verification

- `TestPictureParts` and `TestLongPicturesComeInParts` in `packages/daemon/agents/providers`, the second one for each agent's own message format.
