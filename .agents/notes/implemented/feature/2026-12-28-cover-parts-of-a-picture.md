# Agent Note: A part of a picture can be covered before it is sent

Status: implemented

## Problem

A screenshot often shows more than it is about: a key, a customer's name, an address. Kaji could draw on a picture before sending it, but a box or a stroke of the pen leaves the text readable, and a crop takes away the rest as well.

## Decision

- **Cover is one more tool beside box, arrow, pen and note.** A drag covers a rectangle; it undoes and redoes like every other mark.
- **One solid color over whole pixels.** Blurred or pixelated text can be read again, and the colors at the edge of a pixel that is covered in part can give away what is under it.
- **The marked copy is a new file**, made from the drawn picture, so nothing of the covered part is in it.

## Alternatives considered

- **Blur or pixelate the part**: text under it can be worked out again, above all when its font and size are known.
- **Remove the original from the uploads**: every other mark keeps it, and a user who covered too much could not start again.

## Consequences

- The original stays in the uploads of the project, as with every other mark. It is not part of the message, but an agent that may read the project's files can open it.

## Verification

`TestCoverHides` checks what is drawn. `TestKajiPictureMarkup` covers a part of a picture in the dialog; with a real window it also reads the color from the file that is sent.
