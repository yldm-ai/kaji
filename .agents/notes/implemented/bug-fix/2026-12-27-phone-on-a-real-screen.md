# Agent Note: The phone and tablet apps on a real screen

Status: implemented

## Problem

The phone features of the last days were proved by headless tests only. Used in an iOS simulator they had faults that such tests do not show: a drawing that an agent made was laid out for a desktop and came out in letters of a few points, times in the list of one's own messages were cut, a quote was named by its raw Markdown, a message sent for later was added out of sight, "Tomorrow" and "Next week" were the same moment on a Sunday, the home screen named conversations differently from the app, three rows of the widget were cut in large text, the buttons of one card had two heights, the keyboard stayed over a picture opened large, and a link pressed on the home screen opened its conversation under the page that was open.

## Decision

- A drawing gets the width of the screen as its viewport unless it brings its own.
- The value of a row that must not be cut, as a time, keeps its width, and the title gives way.
- Quotes and side chat results are named by their text without Markdown, once.
- Send later goes to the latest message first, where the waiting one appears.
- "Next week" is left out while it is tomorrow.
- The icon menu, the widget and the Live Activity take the names of the lists. Only several sessions of one workspace keep their own titles there.
- The small widget gives the state its own line, which "Waiting for approval" needs.
- The medium widget shows 3, 2 or 1 rows, by the text size of the phone.
- A link or a pressed notification closes the compose page and the picture viewer. The draft stays.
- The picture viewer puts the keyboard away on a phone and a tablet.
- Toasts stand above the composer of a conversation and its keyboard. They lay over the text field.
- A refused microphone says so in words and leads to the system's settings.
- iOS shows the dark ground of the default theme until the first frame.

## Alternatives considered

- **Shorter times in the list of one's own messages**: a conversation over several days needs the day.
- **The light launch ground, or one for each system appearance**: the app follows its own theme, which is dark unless changed.

## Consequences

What is centered or scrolls inside a zoomed view, the room of the keyboard in sheets, and notifications while the system's service hangs are matters of NSGo (#6493, #5634, #6494).

## Verification required

`TestQuoteNames`, `TestLiveSessionsAreNamedAsInTheApp`, `TestMediumWidgetInLargeText`, `TestSmallWidgetGivesTheStateItsLine`, `TestActionRowKeepsItsTime`, `TestRequestCardButtonsAreEquallyHigh`, `TestViewerPutsTheKeyboardAway`, `TestToastsStandAboveTheComposer`, `TestRefusedDictation`, `TestPhoneSpacesWords`, `TestKajiMobileAppIconMenu`. The drawing and the launch ground only show on a device.
