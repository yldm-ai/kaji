# Agent Note: Export, rewind and retry say what is there

Status: implemented

## Problem

- Copying or saving a conversation right after opening it said that there was nothing to export, because the chat did not hold a row yet.
- `/rewind` and Rewind in the menus always took the last message and did not show which one. When the computer could not say what would happen to the files, nothing stood there, which looks like no change.
- A turn that is tried again after a passing failure said "Trying again in 30 s" for the whole wait and for ever after it.

## Decision

- `ExportActiveConversation` reads the newest page first when the chat is empty, then goes back page by page as before. None of it is put into the chat.
- The rewind dialog and its phone sheet show the message and have buttons to the one before and after it, among the messages the chat holds. Older ones are reached through the history, where each message has its own Rewind.
- A preview that fails sets `RewindPreviewState.Unknown`, and the dialog says that the outcome for the files is not known. Every way to go back stays open, as before, because an older daemon cannot answer either.
- The retry notice counts down from the time of its row and the clock of the computer that runs the session. After the wait it only says that the model could not be reached and which retry it was: the turn may have been stopped during the wait. A row whose wait is over starts no timer.

## Alternatives considered

- Load the older messages from inside the dialog: the dialog would then need its own loading state for what the history already does.
- Read `Retry-After` for the length of the wait: Kaji sees only the text of an agent's error, which seldom has it.

## Consequences

- Exporting an empty session asks the host once and then says that there is nothing to export.
- The buttons of the rewind dialog end at the oldest message that is loaded.

## Verification

- `TestAConversationIsExportedBeforeItIsLoaded` and `TestARewindStepsThroughTheMessages` in `internal/state`.
- `TestPhoneSessionNotes` in `apps/companion/internal/mobile/thread` has one retry that waits and one that is over.
- `TestKajiDeepParityVisualAcceptance` opens the rewind dialog.
