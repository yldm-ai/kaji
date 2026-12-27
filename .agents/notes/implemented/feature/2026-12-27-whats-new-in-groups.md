# Agent Note: What's new in groups

Status: implemented

## Problem

Every pull request adds a sentence to the newest section of the changelog, and the app opens that section once by itself after an update. The section of 0.2.0 had grown to more than 350 sentences, most of them in one list, so nobody could find what matters to them. The few headings it had were at its end, and the last one had collected sentences about everything.

## Decision

- A section begins with at most 8 highlights: what a person has to know before the update, and what is worth trying first. Everything else stands under one of 15 headings, such as Chat, Phone or Files and Git.
- The app shows the highlights open and each heading folded, with the number of its entries, on the computer and on the phone, where the heading is a row as wide as the sheet. The text under a heading is made when it is opened.
- A new line goes under its heading. `TestNewestReleaseStaysReadable` fails when more than 8 lines stand above the first heading, or a heading stands twice or has nothing under it.
- All sentences kept their wording. Only the line above the list, which said once more that agents are now called sessions, was dropped.

## Alternatives considered

- Folding by position, such as all after the first ten lines: it would show what came last, not what matters.
- A tag in front of each line that the app sorts by: the file itself would stay as hard to read as before.
- Shorter sentences: they are the only record of some behaviour.

## Consequences

- Two pull requests that add under different headings no longer conflict.

## Verification

- `TestNewestReleaseStaysReadable` in `internal/changelog`.
- The scenario `TestKajiWhatsNew`, headless in the size of a computer's window and of a phone.
