# Agent Note: The header waits for the state of the checkout

Status: implemented

## Problem

Until the state of a checkout was read, the header of a workspace showed the divider between the place and the branch with no branch after it, a disabled "Push" and a menu in which nothing could be chosen. In a session at work only the divider and the empty menu were left.

## Decision

- The controls after the divider share one row, and the divider shows only while that row has a width. Repositories, the branch and the delivery controls each decide for themselves whether they show, so the divider needs no copy of their conditions.
- Before the state is read the header holds back the button and the menu, as it already did for a folder without a repository. A run in progress, a failed one and an open confirmation stay visible.

## Alternatives considered

- **List the conditions of the three controls at the divider**: they would have to be kept equal by hand.
- **A placeholder in the size of the controls**: whether a folder has a repository at all is not known yet, and an empty frame in a folder without one would vanish again.

## Consequences

If the state can never be read, the header stays without delivery controls. The Changes and Git pages say what is wrong.

## Verification required

`TestHeaderDividesOnlyWhatIsThere`, `TestKajiWorkspaceHeader`, `TestKajiMissingGit`.
