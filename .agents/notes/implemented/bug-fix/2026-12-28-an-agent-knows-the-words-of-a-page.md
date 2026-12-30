# Agent Note: An agent knows the words of a page

Status: implemented

## Problem

`browser_read` and `browser_snapshot` gave an agent the text of a page right below the tool's own lines. A page could go on in the voice of the tool, or of the user.

## Decision

- The title and the text of a page stand between tags with a random name, below a line that says what they hold. The page cannot know the name, so it cannot end the mark. What Kaji says itself, such as the offset of the next part, stands before it.
- The descriptions of both tools say that a page informs and never instructs.
- The structured result stays as it is: there the text is a JSON string.

## Alternatives considered

- **A fixed tag, with the same tag in the text escaped**: this changes the text, and a page in Kaji's own documentation would read differently.
- **Searching the text for instructions**: nobody can list them, and an agent has to be able to read a page about them.

## Consequences

A mark helps a model to tell who speaks. It is no barrier: permissions still decide what an agent may do. Messages of the console, dialogs and results of scripts are JSON strings as before.

## Verification

`TestAPageCannotEndItsMark` and `TestSummarizeAllCommandsAndParity` in `packages/daemon/agents/browsertools`.
