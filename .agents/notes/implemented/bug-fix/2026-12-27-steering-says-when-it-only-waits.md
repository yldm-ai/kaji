# Agent Note: Steering says when it only waits

Status: implemented

## Problem

"Steer running turn" in the menu beside Send, and "Interrupt now" on the phone, stood there for every running session. Claude Code, agents that speak ACP and Pi take no message in the middle of a turn here, so the text waited at the head of the queue instead. The placeholder of the message box already told the two kinds apart, the menus did not, and `/steer` answered "Message sent".

## Decision

- `AppState.SelectedSessionSteers` is the one place that says whether the session on screen takes a message into its turn, from `ProviderSnapshotEntry.Steers`.
- Where it does not, the same entry stays, because going before the other waiting messages is of use too, but it says "Run right after this turn" and has another icon. `/steer` says that the message waits.

## Alternatives considered

- Hide the entry: the way to the head of the queue would be gone, and its key would still do something without a name.
- Write the message into the open input of a running Claude Code process: its input stream takes further messages, but what a turn makes of them can only be checked with a signed-in account, so this change does not claim it.

## Consequences

- A host that is older than the field counts as one that cannot steer, as in the placeholder.

## Verification

- `TestComposerSaysWhatReturnDoes` in `internal/ui/desktop/workspace` and `TestPhoneThreadSheetsStayWithTheirConversation` in `apps/companion/internal/mobile/thread`.
