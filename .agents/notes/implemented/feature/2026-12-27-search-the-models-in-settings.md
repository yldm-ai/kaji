# Agent Note: Search the models in Settings

Status: implemented

## Problem

Settings lists the models of every agent in one menu: for titles and commit messages, for the automatic review and for the backup models. With an agent that offers hundreds of models, all others are a long way down. The model of a profile and those of schedules already had a search field.

## Decision

These menus, the model of a bot and the model of a saved prompt have the search field too. Each row names its agent before the model, so the name of an agent leaves only its models.

## Alternatives considered

- **Fold the models of an agent**: it needs a press for each long list and a place to keep what is folded. The search reaches one agent or one model in the same field.
- **A heading for each agent**: the rows would say the name twice, and the field that shows the choice needs it.

## Consequences

On a phone these choices open on a page of their own, which has had a search from twelve entries on.

## Verification

`TestKajiAIMetadataVisual` and `TestKajiAutoPermissionMode` choose a model in these menus.
