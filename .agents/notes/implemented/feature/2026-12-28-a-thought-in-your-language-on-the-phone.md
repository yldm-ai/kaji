# Agent Note: A thought in your language on the phone

Status: implemented

## Problem

Models often think in another language than their reader's. A reply could be translated, the thought before it could not. And a phone that has trouble with its computer shows the diagnostics, from where nothing led to a report.

## Decision

- The page of a thought has Translate, with the same line under the header as a reply: running, translated, show original. Copy takes what shows.
- "Translate replies" covers the thoughts too, but only one that its reader opens. A turn has many, and each translation uses the metadata model.
- A thought is kept beside the replies under a name of its own (`state.ThoughtItem`), as providers do not name every one. The daemon needs nothing new.
- "Report a problem" stands in the phone's System Diagnostics as well as in Settings, About. It opens the same page, which names versions only.

## Alternatives considered

- **Translating the line of a thought in the list of steps**: the list would ask the model for every thought in it.
- **Translating the thoughts in the transcript of a sub-agent**: they stand there one after another in full, so there is no moment that says which one is read.

## Consequences

- With "Translate replies" on, each thought that is opened costs a request to the metadata model, once for each language.
- A computer that does not translate replies offers it for thoughts neither.

## Verification

`TestPhoneTranslatesAThought`, `TestPhoneTranslatesAnOpenedThought` and `TestDiagnosticsSayWhyTheComputerIsAway`.
