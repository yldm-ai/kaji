# Agent Note: New opens a new form

Status: implemented

## Problem

"New schedule" and "New workflow" in Automations open a form above the list, and closed whatever was open there on the next press. Pressed while an edited schedule or workflow was open or still being saved, the button closed that form and no new one opened. The list shows a saved name before the answer to the save is back, so the edit looks done at that moment. For a workflow the press also replaced the text that was being edited.

A scenario met this under load: it pressed New as soon as the list showed the new name.

## Decision

The button takes back only the new form that it opened itself, and only while that form is not being saved. In every other case it opens a new one. The answer to the save before does not close it, which was so already.

## Alternatives considered

- **Waiting in the scenario until the edit form is gone**: a person who presses at that moment gets the same closed form.
- **A button that never closes**: a second press to take the form back is what the button did since it exists, and Cancel is at the lower end of a long form.

## Consequences

Pressing New while something else is edited drops what was not saved there, as before. The difference is that a new form stands in its place.

## Verification

`TestNewOpensWhileAnotherIsSaved` holds back the answer to a save, presses New for a schedule and for a workflow, lets the answer come and presses New once more.
