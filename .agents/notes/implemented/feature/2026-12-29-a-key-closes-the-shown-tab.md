# Agent Note: A key closes the shown tab

Status: implemented

## Problem

Kaji Desktop shows the chats of a workspace as tabs, but only the mouse could close one. The key everybody knows for it, ⌘W, closed a split or else hid the whole window.

## Decision

- `split.close` closes the split, and without one the tab of the conversation that shows. With only one tab the key stays with the File menu's Close Window.
- It remains one action, so a key that somebody gave to it goes on working for both.
- The tab strip tells the state which tabs it shows, as it alone knows which helpers are folded away. The bindings follow one yes or no made from that, so changing the chat binds nothing again.
- A closed tab comes back from the menu beside the strip, as after the mouse.

## Alternatives considered

- **An action of its own with the same default key**: two actions of the whole window may not share a key, so one of them would have had none.
- **Close the last tab too**: that leaves an empty draft and then needs one more press for the window.
- **Close the files, pages and terminals of the tool beside the chat one by one**: the key closes that tool as a whole today and keeps its tabs. Ending a terminal by a slip of the key would lose work.

## Consequences

- Somebody who used ⌘W to put the window away while several chats were open now closes a tab first.

## Verification

- `TestClosingKeyTakesTheSplitThenTheShownTab` in `apps/kaji/internal/ui/desktop/workspace` presses the key with a split and three tabs.
