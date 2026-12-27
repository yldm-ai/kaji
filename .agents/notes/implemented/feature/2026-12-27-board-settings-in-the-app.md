# Agent Note: Delete a board and choose how its cards work, in the app

Status: implemented

## Problem

`kaji board set` could give a board a mode and a thinking level, `kaji board add` and `kaji board edit` a card a mode, and `kaji board delete` could delete a board. The app could only pick a provider and a model, and a board made there by mistake stayed forever.

## Decision

The board's settings offer the modes of the provider and the thinking levels of the model, and a card's form offers the modes. An empty provider stands for the board's, or the daemon's default, so its models, modes and levels can be picked without naming it, as on the command line. When another provider or model is picked, what the new one does not have is dropped, by the same rule as `kaji board set`.

Delete is in the settings of the board. It asks first and says how many cards go with the board, that their workspaces and conversations stay, and, on a board that is in step with GitHub, that nothing changes there. A session that works on a card goes on. A project always has a board: when its last one is deleted, every app that shows it asks for the boards again, and the daemon answers with a new empty one.

## Alternatives considered

- **Archive or delete the workspaces of the cards as well**, as an option in the question: work that is not merged would go with one press, and Archive on accept and the workspace list already do it one by one.
- **Refuse to delete the last board**: the user would have to make another one first to get rid of a wrong one.

## Consequences

- A thinking level belongs to a board only. Cards have none of their own, in the app and on the command line.
- A mode or level that the provider no longer offers shows as empty and is kept until another one is picked.

## Verification

The scenario `TestKajiBoardSettings` sets both, gives a card its own mode, deletes the board with a phone looking on, and checks that the card's conversation stays.
