# Agent Note: The repeat dialog keeps its width

Status: implemented

## Problem

The dialog "Repeat a prompt" is 440 points wide with 20 points of padding, but its form asked for at least 420. The fields and the Start button ran over the right edge of the dialog.

## Decision

The form takes the width the dialog gives it. The scenario of the feature checks that the fields and the button stay inside the dialog.

## Alternatives considered

- A wider dialog: it would differ from the other small forms for no gain, as the fields fit.

## Consequences

The dialog looks like the other forms, and a later field that is too wide fails the scenario.
