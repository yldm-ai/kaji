# Agent Note: A folded group says what waits in it

Status: implemented

## Problem

A folded group of the workspace list showed its name and a number. A question, a failure or a finish that nobody has read was visible on the row only, so in a folded project or topic it looked as if nothing had happened. The same went for the workspaces nested under a folded parent. Alma had this report from a user and marks its folded groups since.

## Decision

- **The header of a folded group shows the glyph of the most urgent thing that waits on the user behind it**: the shapes and colours of the rows, in the order of `state.AttentionKind`, up to an unread finish. Work that runs, a snoozed workspace and one that is done do not count.
- **A folded parent workspace does the same** beside its arrow, and a folded project also counts what such a parent hides.
- **What the user filtered out does not count**, by label, search or who made the workspace: a folded parent tells only what opening it would show. `ShellUIState.FoldedUnder` applies the filters of the list.
- **Folding takes no conversation out of the list of conversations** above the projects on the desktop, nor out of its search. Folding tidies the workspaces; only a filter leaves something out.
- **On the phone the header of a group keeps its line of words** ("2 waiting"), which says the same folded or open, so it has no glyph beside it. It counts what folded parents hide as well.
- **An open group shows no glyph**, as its rows say it.
- Assistive technology hears it in the label of the control that opens the group.

## Alternatives considered

- **A coloured dot**, as alma has: the rows tell their state by shape as well, and a dot leaves that out.
- **A number of what waits**: a second number beside the number of rows, which one has to learn to tell apart.
- **Open a group by itself when something waits in it**: the list would move under the pointer, and the user folded it on purpose.

## Consequences

- Each folded group looks through its workspaces again when a session changes. Open groups do not.
- Terminals that wait for input have a row in "Needs you" only. That group counts them when it is folded and shows no glyph for them.

## Verification

`TestKajiMobileSpaces` folds a parent workspace on the phone, `TestKajiSidebarStatus` a group of the status list on the desktop. `TestNestedUnderIsWhatAFoldedParentHides` covers what a folded parent hides. `TestAFoldedParentTellsOnlyWhatTheListShows` folds a parent under each filter. `TestAFoldedParentKeepsItsConversations` folds the parent of a conversation that waits.
