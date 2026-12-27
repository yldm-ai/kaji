# Agent Note: Saved prompts on selected text

Status: implemented

## Problem

Selected text could be quoted or asked about in a side chat. What a user asks again and again about a passage ("say it simpler", "turn it into a test") had to be typed each time. Prompts could already hold `{{selection}}`, but nothing in the app ever filled it.

## Decision

- An arrow beside Quote and Ask lists the saved prompts whose text uses `{{selection}}`, and "New prompt", which opens the editor with it in place. On a phone they follow the two buttons of the text sheet.
- **The prompt goes into the composer and is not sent.** The user sees what the passage became, can add to it, and nothing runs from a press beside the pointer.
- A prompt with fields asks for them first, as everywhere.
- The daemon fills the selection in, which it did already, so an older daemon serves this too. A selection is cut to the length of a quote.

## Alternatives considered

- **A kind of prompt of its own with its own page**: the variable says already which prompts are about a passage, for a repository's prompts too.
- **A button for each prompt over the text**: five prompts would cover the lines beside the selection.

## Consequences

- The toolbar over a selection has one more button, also for users without such a prompt, as it is where one is made.

## Verification

`TestPromptUsesSelection` covers which prompts count, the scenario `TestKajiComposerPowerTools` uses one on an answer.
