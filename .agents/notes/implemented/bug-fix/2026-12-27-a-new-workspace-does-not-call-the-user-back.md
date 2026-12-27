# Agent Note: A new workspace does not call the user back

Status: implemented

## Problem

The app goes to a new workspace once the computer has made it. A worktree of a large repository takes minutes, and a user who opened another conversation meanwhile was taken away from it, with the terminal or the pane chosen for the new one on top. Only a dialog opened again for the next task held that back.

## Decision

`CreateWorkspaceInPane` keeps the place the user asked from: the page, the workspace and its conversation. When the user is somewhere else as the workspace is ready, the notice "Created …" offers it, as it already did for a dialog in use, and its button opens the workspace with the pane or the terminal chosen for it.

## Alternatives considered

- **Go there and only leave out the terminal**: typing would still end up in another conversation.
- **Count every press**: a user who scrolls or opens a panel where they are still waits for the workspace.

## Consequences

This holds for every way that makes a workspace: the dialog, a project, an issue, a folder and a command. The dispatch bar of Home and the phone's composer decided this before and stay as they are. A conversation that shows by itself where none was open does not count as a move.

## Verification

`TestCreationLeavesWhereTheUserWent` holds git back, goes to another workspace and opens the new one from the notice. `TestCreatedWorkspaceIsNotOfferedAgain` still takes a user who stayed to the new workspace.
