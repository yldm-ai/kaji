# Agent Note: Each stage of the 3D scene loads only its own models

Status: implemented

## Problem

The campus and the office are two stages built from the same scene file. Each of them loaded every model of the file and hid what belongs to the other one. A hidden model takes as much memory as a visible one: of the 452 MB of textures the campus had on the GPU, about 190 MB were furniture and staff of the office.

## Decision

`keepStage` removes the models of the other stage from the scene document before it is built. The objects stay as empty nodes, because `officeNodes`, `sceneMode` and the poses go through them by name. The staff layer is left out of the campus as a whole, as an empty pool is what that code already handles.

The star and the spirit are in the campus layer but follow the player on both stages, so they keep their models.

## Alternatives considered

- Two scene files: the cast, the lights and the environment would have to be kept the same in both.
- One stage that loads the other part when the player walks through the door: a stage already lives only as long as its view, and going from one to the other builds the next one.

## Consequences

- A model that both stages show has to be in a layer other than `campus` and `office`.

## Verification

TABLE
