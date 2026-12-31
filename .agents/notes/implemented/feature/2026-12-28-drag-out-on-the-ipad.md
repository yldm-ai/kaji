# Agent Note: Drag files and pictures out of the app on an iPad

Status: implemented

## Problem

On an iPad two apps share the screen, and a file goes from one to the other by dragging it. Kaji could take such a file but not give one: `AppState.DragOut` ([Drag a file out of the app](2026-12-26-drag-files-out.md)) works for files that lie on the device, and on a tablet they lie on the computer the app is connected to. The share menu does the same in more steps.

## Decision

- `AppState.DragCopy` (`apps/internal/state/drag_out_copy.go`) offers a file that does not exist on the device yet. NSGo's `Desktop.DragFiles` names it, and `IOS.LoadDragFile` writes it once the other app has taken the drop, so a drag that ends nowhere fetches nothing. Only an iPad has it (`CanDragCopies`).
- Two places offer it: the files of a workspace, and the pictures of the viewer, which shows those of replies, tools, messages and folders alike. A picture is offered once it is read. A diagram that draws itself is not: it becomes a file only when the user picks PNG or SVG.
- On a tablet, holding a file lifts it, so it no longer opens the file's menu there. The button at the end of the row still does. A phone keeps the long press, as there is no app beside it to drop a file on.
- Folders, files over the download limit and files without a connection are not offered, since no drag could deliver them.
- The file comes from the computer it was lifted from, also when the user turned to another one before the other app asked. A lost connection gets five seconds to come back.
- The copies lie in the app's temporary folder, are deleted ten minutes after they were asked for, and what an earlier run left goes with the first drag of the next one.
- A file that cannot be fetched is reported with the message sharing uses.

## Alternatives considered

- Fetching the file when the finger lifts it. The drop would wait for nothing, but every lift would cost a download, and a large file would still not be there in time.
- Keeping the menu on the long press beside the drag. Both answer to the same gesture after about the same time, and the menu would cover the drop.
- Dragging the thumbnails in a conversation. They are smaller copies, and a tap already opens the picture in the viewer.

## Consequences

- Android ignores it: NSGo has no outgoing file drag there yet.
- The other app waits for the download after the drop, with the system's own progress.

## Verification

- `TestTabletDragsAFileToAnotherApp`, `TestTabletSaysWhichFileCannotBeDragged` and `TestViewerDragsAPictureToAnotherApp`.
- Tried on 2027-01-01 on an iPad Pro 11 (iPadOS 27.3) in the simulator, with Kaji in a window over Files: a file from the list and a picture from the viewer arrive in the Files app with the same bytes. The page that shows a picture as a file offers no drag; its viewer does.
- Not tried: a real iPad.
