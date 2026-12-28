# Agent Note: Rows that load late are not new

Status: implemented

## Problem

About 20 seconds after a start with a computer that has many sessions, Home offered "57 new rows" above a list of 8. Two faults came together:

- Home and the sidebar hold their layout while the pointer or the keyboard focus is in the list, and count what arrives meanwhile. With the pointer there before the computer's first answer, everything that answer listed was held back and counted.
- The count took in every row held back, also those of Working, which is folded, and those behind Show more. Letting the list go then showed only a few of them.

## Decision

- The first sessions and workspaces over a connection enter a held list. `AppState.listedFrom` is the connection whose first lists are in, so a later refresh over it admits nothing, and one that failed in part is followed by another try. A computer beside the active one counts with the first list of its background session, or the first poll that answers after it was away.
- On Home the rows on screen stay where they are, and those admitted join at the end of their sections (`admitRows`). A row there can carry the buttons that answer a permission, so it must not be replaced under the pointer by another computer's.
- The sidebar takes its layout anew, as it already does when the user opens a workspace the held one lacks. Its rows only open what they name.
- Another active computer or another host filter is the user's own choice, so the held layout is taken anew on it. The sidebar has the active host in `sidebarView`.
- The counts are of the rows that show once the list lets go: none of a folded section, and on Home no more than the first `HomeSectionRows` of a section that is not shown whole.

## Alternatives considered

- Not holding the list before the first answer. The rows of a second computer, or those after a reconnect, would still be counted.
- Counting nothing for some time after the start. A slow computer takes longer than any fixed time, and a task that finishes in it would go unmentioned.

## Consequences

While the pointer rests on Home, rows can appear below those on screen as a computer answers. A section that grows moves the sections under it down.

## Verification required

`TestTheFirstListsOfAComputerAreNotNew`, `TestAnotherComputerJoinsTheHeldList` and `TestNewRowsCountOnlyWhatWillShow` in `apps/kaji/internal/state/held_list_test.go`. The scenarios of `apps/kaji/internal/uitest/navigation` cover the held lists with a real pointer.
