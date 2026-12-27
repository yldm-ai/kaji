# Agent Note: More ways to translate

Status: implemented

## Problem

A reply could be translated into the language of the app only, its translation took the place of the original, and a passage could not be translated alone. People who read in a second language compare both texts, and some read replies in another language than they use the app in.

## Decision

- Settings, General: "Translate into" is the language of the app unless another is chosen, and "Show the original with it" keeps the original above the translation with a line between them.
- Both texts are one Markdown document, so every place that shows, copies or reads a reply needs nothing new.
- The arrow beside Quote and Ask on selected text has Translate. It opens a dialog, or a sheet on a phone, with the selected text, its translation and Copy. Closing it stops a translation that is on its way.
- The daemon already took any language, so older ones do all of this.

## Alternatives considered

- **Two columns**: a conversation is too narrow for them, and on a phone there is no room at all.
- **The translation of a selection inside the message**: the text around it would move while it is read.
- **A field for any language tag**: a list under the languages' own names is found faster, and the daemon's names cover it.

## Consequences

- A translation in another language is asked for again; both are kept only for the language that is set.
- With both texts, Copy takes both.

## Verification

`TestTranslateIntoAnotherLanguage`, `TestTranslateASelectedText` and `TestKajiReplyTranslation`, which has pictures of the dialog and of both texts.
