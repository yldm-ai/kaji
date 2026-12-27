# Agent Note: What's new in groups

Status: implemented

## Problem

Every pull request added a sentence to the newest section of the changelog, and the app opens that section once by itself after an update. The section of 0.2.0 had grown to more than 350 sentences, most of them in one list, so nobody could find what matters to them. The few headings it had were at its end, and the last one had collected sentences about everything. Two pull requests that added at the end of the same list conflicted, which with dozens of open branches was nearly every pair of them.

## Decision

- A section begins with at most 8 highlights: what a person has to know before the update, and what is worth trying first. Everything else stands under one of 15 headings, such as Chat, Phone or Files and Git.
- The app shows the highlights open and each heading folded, with the number of its entries, on the computer and on the phone, where the heading is a row as wide as the sheet. The text under a heading is made when it is opened.
- A pull request leaves its news in a file of its own in `changelog.d`, under the heading they belong to. The app embeds the folder and `changelog.Collect` puts the files, by name, at the end of those headings in the newest section, so nothing has to run before a release.
- `make changelog` writes the same result into `CHANGELOG.md` and removes the files. It is needed only before a new section is begun, as the files always count to the newest one.
- `TestFragmentsUseAHeadingOfTheChangelog` fails on a heading that the changelog does not have, which would show as a group of its own. `TestNewestReleaseStaysReadable` fails when more than 8 lines stand above the first heading, or a heading stands twice or has nothing under it.
- All sentences kept their wording. Only the line above the list, which said once more that agents are now called sessions, was dropped.

## Alternatives considered

- Folding by position, such as all after the first ten lines: it would show what came last, not what matters.
- A tag in front of each line that the app sorts by: the file itself would stay as hard to read as before.
- `merge=union` for `CHANGELOG.md` in `.gitattributes`: GitHub ignores it when it merges a pull request, and both sides of an edited line would stay.
- A folder per version in `changelog.d`, which would need no command: a pull request that is open while a section is begun would land in the older one, which the app no longer opens by itself.
- Collecting the files at every release: releases are made from a push, and a commit back to the main branch would start the next one.
- Shorter sentences: they are the only record of some behaviour.

## Consequences

- Two pull requests no longer conflict in the changelog.
- `CHANGELOG.md` alone is not the whole text between two runs of `make changelog`.

## Verification

- `TestNewestReleaseStaysReadable`, `TestCollectAddsTheNewsToTheNewestRelease` and `TestFragmentsUseAHeadingOfTheChangelog` in `internal/changelog`.
- The scenario `TestKajiWhatsNew`, headless in the size of a computer's window and of a phone.
