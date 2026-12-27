# Agent Note: Several places of a page go out as one message

Status: implemented

## Problem

Design mode of the browser held one element. A second click replaced the first together with nothing said about it, so a page with five things to change took five messages and five turns. What is not an element, such as the empty space between two cards, could not be picked at all.

## Decision

- **Picks are collected.** Each click adds a row with its own field for what to change. One button sends all of them as one message with a numbered part for each. A single pick reads as before.
- **An area is drawn with the mouse.** A drag of more than six pixels is an area, a click stays an element. The session gets the size of the area and the innermost element around it, as that is what it can find in the code.
- **The page shows the numbers.** Every pick stays marked in the page with the number of its row, in the coordinates of the document, so it scrolls along. The marks go when the row is removed, the message is sent or the mode ends.
- **Each pick has a picture of its own**, cut from the picture of the view: an area as drawn, an element with 120 pixels around it. A page that does not say its size gets the whole picture as before.
- **The same element twice is one row** and keeps its note.
- Picks may come from several pages. Each carries its address, and a page is only told about the marks that belong to it.
- An upload that is under way holds the message back, and the picks and notes stay.

## Alternatives considered

- **Shift and click to add another**: a mode inside the mode that nobody finds. Removing a row is one click, so adding is the default.
- **One picture with all marks**: less data, but places of a long page are not in one view, and small elements are hard to read in it.
- **Every element inside an area**: a list of dozens of selectors for one sentence of request. The element around it and the picture say the same.

## Consequences

- The marks stand where the elements were when they were picked. A page that changes its layout afterwards does not move them.
- Sending adds one picture for each pick. The composer's own limits for attachments apply.
- The marks and the outline are in the pictures.

## Verification

`design_pick_test.go` covers the message for one and several picks and the cut of the pictures. `TestSeveralPicksAreListedAndMarked` covers the list, the marks, a repeated element and a removal. `TestKajiBrowserPicks` picks an element and an area in the app, in a real web view where there is one. `TestDesignInstructionStaysWhileAnUploadHoldsItBack` and `TestDesignModeGivesThePagesBack` hold as before.
