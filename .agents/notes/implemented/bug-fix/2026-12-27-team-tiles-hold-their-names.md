# Agent Note: The tiles of the Team page hold their names

Status: implemented

## Problem

On an iPad the Team page is the list beside a conversation and about 320 points wide. Its three tiles had the same width whatever they said, so "Operations" ran over the edge of its tile.

## Decision

The tiles still share the width evenly, but none becomes narrower than its longest word. The others give up what it needs, and where the three words do not fit side by side, as with large type, the last tile stands in a row of its own.

## Alternatives considered

Cutting the name short leaves a button nobody can read. Smaller type below a certain width would look different from every other tile. Always two rows cost room above the people, for whom the page is there.

## Consequences

On a phone of the usual width nothing changes. In a narrow list the tiles differ a little in width.

## Verification

The scenario of the Team page starts the app 320 points wide in English and compares the frame of each name with that of its tile. It fails without the change.
