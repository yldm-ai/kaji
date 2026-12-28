# Agent Note: A board card has a thinking level of its own

Status: implemented

## Problem

A card could run on another agent, model or mode than its board, but always thought at the board's level. A board of small chores and one hard question had to be set for one of them. A card on another agent than the board's had no way to a level at all.

## Decision

- **`BoardCard.ThinkingOptionID`** is empty for the board's level, like the card's other settings, and `BoardCardSessionConfig` puts it into the session.
- **The levels a card offers are those of the model it will run on**: its own model, else the board's when it runs on the board's agent.
- **It goes with the model.** Another agent or a model without the level clears it in the app; another agent clears it with `kaji board edit` and, for cards that follow the board, when the board changes its agent.
- **The command line and the board tools of agents have it too**, as `--thinking` and `thinking`. The command line refuses a level the model does not have.

## Alternatives considered

- **Another board for the hard cards**: splits work that belongs together, and still gives no level to a card on another agent.
- **Offer every level of every model**: the session would refuse or ignore a level its model does not have, long after the card was written.

## Consequences

- A card keeps its level when the board changes its own, as it keeps its model and its mode.

## Verification

`TestBoardHelpers`, `TestDispatcherProviderChangeFitsTheCardsThatFollowTheBoard`, `TestBoardCardModeCeiling`, `TestCLIBoardProviderChangeDropsTheOldModel` and `TestKajiBoardSettings`, which picks a level in the card and reads it from the session the card starts.
