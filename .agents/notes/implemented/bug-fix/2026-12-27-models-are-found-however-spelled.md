# Agent Note: Models are found however their name is spelled

Status: implemented

## Problem

The model browser looked for the query as one piece of text in the name or the ID of a model. "opus55", "gpt 6" and "claude opus" found nothing, although the names are written "Opus 5.5" and "GPT-6" and their IDs with dashes.

## Decision

- **When no model has the query in its name, its words are looked for one by one**, in the name of the provider and in the name and the ID of the model, with letters and digits only on both sides.
- **The plain search goes first** and keeps its result. "sonnet 12" would otherwise also list the models of a provider whose name has a 12 in it.

## Alternatives considered

- **Fuzzy search with a rank**, as the command center does for sessions: with model names it finds too much, because most of them share the same few letters and digits.

## Consequences

- The desktop's model browser and the phone's use the same function, so both find the same models.
- A typing mistake still finds nothing.

## Verification

- `TestModelsAreFoundHoweverTheirNameIsSpelled` in `apps/kaji/internal/ui/modals`.
