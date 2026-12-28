# Agent Note: The remote desktop's keys lock, close and listen

Status: implemented

## Problem

The [key bar of the remote desktop](2026-12-26-remote-desktop-sound-and-keys.md) has the shortcuts for editing. Locking the computer, closing a window, seeing all windows and taking a screenshot still took two or three modifiers and a letter from the phone's keyboard. Longer text had to be typed on glass or with the dictation key of the system's keyboard, which ignores the engine chosen in Kaji.

## Decision

- The strip of shortcuts gains Show all windows, Screenshot, Close the window and Lock, in the keys of the host's system. They come after the keys for editing, and locking comes last.
- A system without such a key has no button. Linux has none for all windows and screenshots that its desktops share. Windows takes the key that locks from its own keyboard alone and ignores one a program sends, so there is no button there either.
- A microphone stands beside the text field. A tap listens, the next one types what was heard, and a cross drops it. It is `state.HoldTalk` with the engine dictation is set to, so the words are typed once and whole, not as they are guessed.

## Alternatives considered

- **Typing the words while they are recognized.** An engine corrects earlier words, and text typed on another computer cannot be taken back reliably.
- **Sending on release, as the message box does.** Both hands may be on the picture meanwhile, and a sentence for a document is longer than an answer to an agent.
- **A message to the host that locks Windows.** It needs a new input and an own call on Windows. Worth doing when somebody asks for it.

## Consequences

- The buttons send the combinations that systems come with. A user who changed them gets what they changed.
- Command+W closes a tab where a Mac app has tabs.

## Verification

- `TestRemoteShortcutsOfEachSystem` compares the keys for each system, and the scenario `TestRemoteDesktopFromPhone` reads what the host receives, spoken text included. No real computer was locked.
