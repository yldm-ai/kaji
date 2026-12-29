# Agent Note: Sharing, talking and new messages in the phone's conversation

Status: implemented

## Problem

A long reply that arrived while the phone was in the pocket had to be searched for: only the desktop had a line above what is new. A reply or a file of the workspace could not go to another app. Videos had to be saved to Files before they could be attached, and files dragged from another app on an iPad fell through an open conversation. To answer an agent by voice, the user had to start dictation, stop it, wait and press Send.

## Decision

- The phone keeps the same kind of read mark as the desktop, `workspace.Reading`. A conversation counts as read while it is the page on top, the app is not in the background and the computer answers. The line and its count come from `chatview.PhoneUnread`, which counts prompts and replies and not the steps between them.
- The button over the line goes as soon as the line has been seen. The way down says how many messages arrived below.
- `AppState.ShareFiles` fetches the files first and opens the system's share sheet once all are there. A file that is missing or larger than a download may be stops the whole share, so nobody sends half of what they chose.
- A text that is shared goes through `protocol.MaskKeys`, as the export of a conversation does, and so does the connection log. Copying stays as it reads.
- Files are chosen with a mark in the place of their icon and stay chosen across folders. The bar under the list shares or attaches them.
- The file list and preview attach a workspace file once per draft, using its full path just as removal and undo do. Two folders can have files with the same name.
- The plus button opens the tools for adding to a message. Permissions and thinking levels live in the conversation settings. The provider list has its own submenu so that a long list leaves room for the other settings above the keyboard.
- Videos have a row of their own that uses the system's picker for media, which leaves them on disk. Pictures keep the picker that makes them smaller.
- Holding the microphone takes a message (`state.HoldTalk`). It uses the engine dictation is set to. The words stay in a card over the message box until the microphone is let go: anywhere they are sent, on Edit they go into the message box, on Cancel they are dropped.
- The voice conversation, which a long press opened before, is a row behind the + button.

## Alternatives considered

- **One picker for pictures and videos.** One row less. The media picker hands out the pictures as they are, up to a size no agent takes and in formats some cannot read.
- **Writing the spoken words into the draft while the microphone is held.** That is what dictation does. The message box opens with the first word, which takes the microphone away from under the finger, and a canceled message would have to be taken out of the draft again.
- **Slide directions without buttons.** They need a text to explain them. The finger can see and reach the buttons, and they still work when the system takes the touch away, as its question for the microphone does.
- **Send on release as a setting beside the voice conversation.** Two meanings for one gesture, of which each user finds one by accident.
- **Sharing the files that could be fetched and naming the others.** The share sheet opens before anybody has read the message.

## Consequences

- A tap starts dictation in the message box. The box owns the recording because the first words replace the microphone button with the one beside Send.
- The recognizer can return words and then report no speech. The message box and task editor keep those words and ask the user to check the text. Only the transcript from this recording counts, since the field may already have contained a draft.
- An engine that stops by itself, as the system's does after a minute, starts again behind the words it heard while the microphone is still held.
- If the recognition breaks off, what was heard goes into the message box and is not sent.
- A video may be 16 MB large, the limit of every attachment.

## Verification

- `TestPhoneKeepsOneAttachmentPerWorkspacePath` adds a selection to a draft that already has one of the files. `TestWorkspaceFilesShareAnIdentityAcrossTheListAndPreview` adds the same file by relative and absolute path and tries undo after reattaching it.
- `TestPhoneComposerSettingsStayOutOfAttachments` opens both menus, changes the thinking level in a new conversation and checks that the draft stays put.
- `TestPhoneComposerSettingsWithoutTextOrFocus` opens the model picker with an empty draft and the keyboard dismissed. The composer should collapse only after the menu closes.
- `TestPhoneConversationShowsWhatIsNew`, `TestPhoneSharesSeveralFiles`, `TestPhoneTakesVideosAndDroppedFiles`, `TestPhoneSendsAHeldMessage` and `TestPhoneHeldMessageOutlivesTheTouch` run the pages headless, the files against a host that hands them out. `TestHeldMessage` and those beside it run the engines' ends.
- `TestPhoneDictationSurvivesOpeningTheComposer` checks that a partial result can grow into a full sentence. `TestPhoneStopsDictationFromTheExpandedComposer` stops it from the second button and checks the draft.
- `TestAFirstPhotoStaysInTheDraftUntilSend` checks that uploading a photo and removing it without pressing Send never starts a conversation.
- On an iPhone XR, dictation stopped at the first character before the fix. In a later microphone test, the draft kept growing after the box opened and retained the words on stop. A separate speaker test reproduced a no-speech error after the first two characters appeared.
- `TestDictationDistinguishesPartialSpeechFromSilence` ends both recordings with the same error and checks the text and notice with a pre-existing draft.
- The camera opened from the attachment menu on the XR. The permission dialog now mentions both pairing and attaching a photo. The photo library, the share sheet and a drag between two apps remain unverified on the device.
