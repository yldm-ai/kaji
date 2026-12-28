# Agent Note: Page text stays text

Status: implemented

## Problem

In design mode the page itself reports what the user picks, so everything in a pick is written by the page, and a hostile page can send picks of its own while the mode is on. Selector, tag, styles, address and HTML went into the user's message as they came: a line break and a closing fence in them were enough to write further lines, which an agent reads as the user's request. A page could also bring its own picture when Kaji could not take one, send picks without end, and send them from a tab behind the one that is shown.

The web app that a daemon serves could be shown in a frame of any website. Without a password this computer is the owner there, so such a site could lead the user's clicks, for example on Allow.

## Decision

- What a page says goes into the message through `CodeSpan` and `CodeBlock`: one line, bounded in length, in a fence that is longer than any run of backticks in it. The log of a failed check goes the same way, because whoever opens a pull request writes it.
- The picture, the note and the key of a pick are not read from the page. At most 50 picks wait, and only the tab on screen adds one.
- The web app answers with `frame-ancestors 'self'` and `X-Frame-Options: SAMEORIGIN`, the daemon's own page with `frame-ancestors 'none'` as the fleet page does.

## Alternatives considered

- **Take out backticks and line breaks**: a selector may hold both, and the agent then looks for something that is not in the project.
- **A frame around the page's text with a random mark**, as the own agent's web tools use: this message is read by people too.
- **Check the origin of the frame in the app**: the page would have to be loaded and drawn before it can refuse.

## Consequences

A page can still say misleading things inside the code, and the user sees them in the list before sending. The tag now shows in the chat, which took `<button>` for HTML and hid it.
