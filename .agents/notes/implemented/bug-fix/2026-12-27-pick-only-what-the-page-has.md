# Agent Note: The design mode shows only elements the page really has

Status: implemented

## Problem

The button that picks an element in design mode waited 0.7 seconds for the page. When the page answered later, refused the script or had been opened after design mode came on, Kaji showed an element that did not exist: a `section.hero` with made-up HTML and styles. The session was then asked to change it.

## Decision

The button asks the page for the element the pointer outlined last, or else for the first heading, button or link, and brings the page script along in case the page does not have it yet. When there is no answer within five seconds, or the script fails, a short notice says that nothing was picked and to click one in the page.

HTML that is cut at its limit is cut between characters.

## Alternatives considered

- **Wait longer before the made-up element appears**: no element is better than a wrong one, however long the wait.

## Consequences

A page that hangs shows its notice after five seconds instead of an element after 0.7.

## Verification required

`TestPickButtonShowsOnlyWhatThePageAnswered` presses the button on a page that answers, one whose script fails and one that hangs. `TestDesignPickCutsHTMLBetweenCharacters` sends an element with long HTML.
