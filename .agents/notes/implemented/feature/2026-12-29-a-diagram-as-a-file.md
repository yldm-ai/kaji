# Agent Note: A diagram as a file

Status: implemented

## Problem

A diagram of a reply opens large, but only its Mermaid source could be taken out of the app. For a document or a message people took a screenshot of it, which is as sharp as their screen and cuts off what does not fit.

## Decision

The large view of a diagram has Save, and on a phone Share, which ask for PNG or SVG. nsgo-rich makes both: the SVG from the layout, set in Arial so that it looks the same without the fonts of this computer, and the drawing that the app renders as a PNG at twice its size, or as large as NSGo renders one. Both have the colors and the background of the theme that is on. Save among the photos of a phone is for the PNG, as photo libraries take no SVG.

`Picture.Export` makes the file. A table opened large has none and keeps only Copy.

## Alternatives considered

- Capturing the view: it holds only the visible part at the zoom that is set.
- Two buttons for each kind: four more icons in a bar that a phone has little room for.

## Consequences

Icons are missing in the SVG. Pictures that a diagram loads are missing in the PNG.

## Validation

`TestADrawingIsSavedAndSharedAsTheKindChosen` covers the menu on a computer and a phone, `TestADiagramMakesFiles` the files, also of a diagram larger than a rendered picture may be, and `TestKajiCodeInReplies` goes through a conversation.
