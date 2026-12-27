# Agent Note: Changing messages, drawing on pictures and quoting files on the phone

Status: implemented

## Problem

The phone's conversation lacked what the desktop's has for one's own messages and for what one points at: a message could not be changed or sent again, a picture could not be drawn on, and lines of a file could not be quoted. A press on a picture that waited in the message box took it out instead of showing it.

## Decision

- The menu of one's own message has "Edit and send again" and "Send again", with the same rules as on the desktop: the message box says that a message is being changed and what sending does, and leaving it brings the draft back. Sending again asks first when it stops a running turn or takes later messages out.
- A picture in the message box opens large when pressed; the end of its card takes it out.
- A picture of a message, sent or waiting, has the pencil in the viewer. Drawing gets the whole screen: the picture in the middle, the tools under it where a thumb reaches them, undo, redo and "Add to message" on top. The desktop keeps its dialog, made of the same parts.
- With text selected in a file, a button at the foot of the page quotes it. It stands there because the ends of a selection and the system's own menu are at the text. The quote names its lines, as on the desktop.
- The menu of a link to a file in a reply copies its path or its reference, as in a document. "Show in files" stays out of it on the phone, which has no file tree beside the conversation.

## Alternatives considered

- **Draw in a sheet**: a drag that draws and a drag that closes the sheet would be the same movement.
- **Open the drawing page from the message box at once**: most presses only want to see the picture.
- **Quote from the system's edit menu**: NSGo does not let an app add an item to it.

## Consequences

A picture is not zoomed while it is drawn on. The marked copy joins the message box of the conversation on screen, also when the picture was in an earlier message.

## Verification required

`TestKajiMobileChangesMessages`, `TestPhoneQuotesFromAFile`, and on the desktop `TestKajiPictureMarkup`, `TestKajiMessageActions` and `TestKajiFileQuotes`, which share the parts.
