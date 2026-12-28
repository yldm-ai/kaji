# Agent Note: Files and tabs answer the mouse

Status: implemented

## Problem

What other editors and browsers do with the mouse was missing in places. A row of the file tree had its menu behind the "…" button only, the header of a changed file and a picture in a reply had none, no tab closed with the middle button, a workspace could be renamed from its menu only, and neither the branch nor the number of the pull request could be copied.

## Decision

- **A right click opens the menu that is already there.** A row of the file tree opens the one of its "…" button. A changed file, in its header and in the tree of the changes, and a picture of a file in a reply open the one of a file named in a reply. Of a deleted file, and of one in an older commit, only the name can be copied.
- The file tree has one menu for all rows, which the row under the pointer fills, because it can have thousands of rows. A file the filter found has the entries that leave the files as they are: the list of matches would not follow a change.
- **A middle click calls what the close button calls**, so a file with unsaved text and a terminal with a running program ask as they do there. A tab without a close button, such as Chat or the last page of the browser, does not hear it. The tabs of the browser also get the menu of the other tabs.
- A tab of terminals that is closed that way comes to the front first, so the question is about what is on screen.
- **A double click asks for the new name** of a workspace in the sidebar and in the row of tabs, and of a terminal. The first click still opens it.
- The menus of a workspace copy the name of its branch and the number of its pull request, as `#91` or `!91`, each while there is one.

## Alternatives considered

- **A second, shorter menu for the right click**: two lists for one file would drift apart.
- **A context menu for each row of the tree**: every row would keep the state of a menu that is almost never open.
- **Closing on the middle button going down**: a click that was a slip could not be taken back by moving away, as it can with the close button.

## Consequences

- A double click on a workspace also opens it.
- A double click on the divider of the split or of the terminal gives back the even split and the first height of the terminal. Both return the size they were dragged to, so NSGo tells them by `OnReset` when it wants the default (https://github.com/nsgo-dev/nsgo/issues/7074).

## Verification

`TestMiddleClickClosesATab`, `TestBrowserTabsCloseByMouse`, `TestRightClickOnAFileOfTheTree`, `TestRightClickOnAChangedFile` and `TestWorkspaceRowByMouse`. The scenarios of terminal splits and of closing a file with unsaved text take the middle click, and the one of file references a picture.
