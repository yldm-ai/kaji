# Agent Note: The outline fits beside the tool rail

Status: implemented

## Problem

A check of main found three small faults, each left behind by another change.

- The tool rail of Kaji Desktop takes 42 points from the workspace. Half of a window of 1840 points with the files open went from 634 to 613 points, below the 620 that the outline of a Markdown file asks for, so the outline was gone.
- The fast path of saved prompts took `{{[name]}}` for a field called `[name]` and rendered nothing. The template library reads the brackets as a way to write the name.
- Runs started by hand no longer count toward the limit of a schedule, and the acceptance scenario of automations still waited for "1/5 runs".

## Decision

- The outline shows from 600 points on. The document keeps 400 beside it.
- A template with a name in brackets goes to the library instead of the fast path.
- The scenario expects "0/5 runs" after a run by hand.

## Alternatives considered

- Hide the rail while a document is open beside the conversation: the tools would come and go with the kind of file.
- Take the brackets off in the fast path: it would be a second reader of the same grammar, for a spelling that hardly anyone uses.

## Consequences

A split between 600 and 620 points shows the outline where it did not before. It can be closed with its button, as always.
