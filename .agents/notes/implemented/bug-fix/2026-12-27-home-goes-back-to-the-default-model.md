# Agent Note: Home goes back to the default model

Status: implemented

## Problem

Home starts a new session with the model used last. Once a model was chosen, the menu had no way back to the agent's own choice. It also listed the models that Settings hides, and a newly chosen model kept the thinking level of the one before.

## Decision

- A row "Default" stands above the models. It sends no model, so the agent decides, and it forgets the model last used, which would otherwise come back with the next session (`HomeState.SetModel`).
- The menu lists the shown models only, plus the current one, as the message box does (`VisibleModels`).
- A model comes with the thinking level last used with it.

## Alternatives considered

- The same row in the menu of the message box: it always resolves to a model that the list holds, and that one can be chosen there.

## Consequences

- An agent that changes its default model changes the sessions started this way too.

## Verification

- `TestHomeGoesBackToTheDefaultModel` in `internal/state`.
- `TestKajiFavoriteModels` chooses a favorite on Home and goes back.
