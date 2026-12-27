# Agent Note: Kaji Desktop's terminals stay with their workspace

Status: implemented

## Problem

The scenarios, run in the layout Kaji Desktop got with #984, showed two faults. The terminals below the conversation closed for good as soon as another workspace, another host or Settings was opened, because the app keeps one workspace id for them. The button that opens the canvas stayed while the canvas was open beside the conversation.

## Decision

- **Open terminals belong to the remembered layout of a workspace** (`WorkspaceLayout.Dock`), beside its panes, its files and its split. They come back with the workspace and after a restart. Kaji Studio, which has no terminals below a conversation, stores nothing.
- **The dock follows the selected workspace**, so going from one workspace with open terminals to another shows the terminals of that one.
- **The canvas button goes away wherever the canvas is open**, in the main view or beside the conversation.

## Alternatives considered

- **Keep the terminals open over every workspace**: they show the terminals of the selected workspace, so an empty strip would follow into workspaces that never had one.
- **Remember them for the running app only**: the panes beside a conversation outlive a restart, and terminals keep running in the daemon, so their place should too.

## Consequences

A layout stored by an older version has no terminals open, as before.

## Verification

`TestWorkbenchKeepsTheTerminalsOfEachWorkspace` opens them in one workspace, looks at Settings and at a second one, and reads what the next start restores. `TestKajiDesktopTerminalsStay` goes back and forth between two workspaces with open terminals. `TestKajiTerminalSplits` leaves a workspace with two terminals and comes back to them.
