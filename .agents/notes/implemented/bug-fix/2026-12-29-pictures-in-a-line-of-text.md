# Agent Note: Pictures in a line of text have a size

Status: implemented

## Problem

A picture that shares its paragraph with text, such as one right after the words that name it, did not show. It kept 240 points of height with nothing in them. Kaji gave every picture of a text the full width in percent. In a line of text NSGo lays a picture out in a view as wide as its content, and a percentage of that is nothing.

## Decision

- **A picture has its own size** (`linkedPicture`), at most 240 points tall and as wide as the text. The size is read from the file's header before the picture is drawn, so nothing moves.
- **A size that is not known yet** (a picture of a web address, an SVG) comes with the drawn picture. Until then it has the full width, and 24 points in a line.
- **One rule for both places.** A picture on its own stands in the middle as before. A small one is no longer enlarged to 240 points, and a wide one has no empty bands above and below it.

## Alternatives considered

- **Tell the app whether a picture stands in a line** (a field of NSGo's `textview.Image`): not needed once the picture has a size, and the two places would then follow different rules.
- **Three quarters of a line tall**, NSGo's own default in a line: right for a badge, too small for the pictures agents put behind a sentence.

## Consequences

- A picture in a line makes that line as tall as the picture.
- It needs the NSGo that keeps an inline image within its text (nsgo-dev/nsgo#7172). Before it, a picture wider than the text ran past the edge of the line.

## Verification

`TestLinkedPictureSize` lays out a small, a tall and a wide picture on its own, in a line and after a line, each with and without a menu around it.
