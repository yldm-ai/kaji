# Agent Note: The number of workflow steps is written in the app's language

Status: implemented

## Problem

The list of saved workflows wrote the number of steps with a fixed English text, so it said "1 steps", and it stayed English in a Japanese or Chinese app while the number of states beside it was translated.

## Decision

The list uses `phThreadSteps`, the message that already counts steps in all three languages.

## Alternatives considered

A message of its own for workflows would hold the same three texts a second time.

## Consequences

The trigger keeps the word that the YAML of the workflow uses, such as `manual` or `cron:0 3 * * *`.
