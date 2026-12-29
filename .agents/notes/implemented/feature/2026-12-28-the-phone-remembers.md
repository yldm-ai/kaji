# Agent Note: The phone keeps the last conversations

Status: implemented

## Problem

The phone and tablet app held what a computer sent only in memory. After iOS had ended the app, or after a start on the way with the computer asleep at home, there was an empty list, although the user had read the conversation an hour before. Files that were opened could already be read offline, conversations could not.

## Decision

- **A copy of the list and of the last messages** is written per computer: at most 60 messages of 40 conversations each, 512 KB for one conversation, 64 MB for all. What was written longest ago goes first. Only conversations the user opened have messages; of the others the list holds the title and the last sentence of each side that it shows.
- **It holds the messages alone.** `keepProject`, `keepWorkspace`, `keepSession` and `keepRow` name the fields that are written, so a new field of the protocol is left out until someone adds it. Attachments, commands and their output, files, environments, permission requests and questions are not among them, and `protocol.MaskKeys` runs over every file.
- **Nothing can be done from a copy.** A session in it never runs and has no request, so there is nothing to approve. What the user writes goes to the queue for offline messages, as with a lost connection.
- **It is written 15 seconds after a change** and when the app leaves the screen. The timer belongs to the app, not to the effect that sets it: an effect stops its timers when it runs again, and the next change of the list would have ended the write for good.
- **It says how old it is.** The bar over the page reads "Offline copy from 14:05" until the computer has sent the same list or conversation anew. A conversation that was not kept says so, where it showed an empty page before. One that was kept only from some message on says at its top that older messages are on the computer, without a button, as there is nothing to load them from.
- **It is in the system's folder for caches**: `Library/Caches` on iOS, `getCacheDir()` on Android. iCloud, a backup on a computer and Android's backup leave these folders out. iOS encrypts files of an app until the first unlock after a start unless told otherwise, and Android's storage is encrypted by file in the same way.
- **It is deleted** with the computer, when the computer refuses the pairing, when this device may no longer read there, and when the user turns the switch off. A write or a read that was under way at that moment is dropped (`epochs`). A list that no longer names a conversation deletes its messages. Files of computers the app does not know are deleted when it starts.
- **The computer always wins.** The copy shows only where this run of the app has heard nothing, and the rows of a copy leave the conversation before the computer's own are merged into it.

## Alternatives considered

- **A database**: it would bring search over the copies, which nobody asked for, and make deleting a matter of its vacuum. Whole files are deleted by deleting them.
- **The app's data folder with the attribute that excludes a file from backups**: the system would not take the space back when it runs short, and each file needs the attribute again after it is replaced.
- **A key in the keychain and encryption of our own**: iOS and Android encrypt already, and an own cipher would change the app's answer about encryption in the App Store.
- **Complete protection, readable only while the phone is unlocked**: the app also writes when it leaves the screen, which can be because the phone is being locked, and the write would then fail.
- **Commands and their output too**: they hold file contents and environments, and make most of the size.

## Consequences

- The system may empty the folder when the phone runs out of space. The app then starts as it did before.
- A key without a known shape and a password that stand in a message are in the copy as they are in the conversation.
- A computer reached over SSH that refuses the sign-in keeps its copy until it is removed, as the refusal there says nothing about a pairing. An error of a proxy that speaks of authentication deletes the copy although the pairing stands, which costs only the copy.
- An offline conversation shows no steps between the messages.
- The switch is the device's own, also when it uses several computers.

## Verification

`TestPhoneShowsWhatItKept`, `TestACopyWithoutTheFirstMessagesSaysSo`, `TestPhoneForgetsWhatItKept` (switch, removed computer, revoked pairing, unknown computer), `TestOnlyMessagesAreKept` and `TestPhoneCopyLimits`; the scenario `TestKajiMobileOfflineConversation` reads, starts anew without the computer and turns the switch off. The protection of the files was not checked on a real phone.
