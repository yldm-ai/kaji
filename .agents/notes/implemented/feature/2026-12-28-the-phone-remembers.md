# Agent Note: The phone keeps the last conversations

Status: implemented

## Problem

The phone and tablet app held what a computer sent only in memory. After iOS had ended the app, or after a start on the way with the computer asleep at home, there was an empty list, although the user had read the conversation an hour before. Files that were opened could already be read offline, conversations could not.

## Decision

- **A copy of the list and of the last messages** is written per computer: at most 60 messages of 40 conversations each, 512 KB for one conversation, 64 MB for all. What was written longest ago goes first. Only conversations the user opened have messages; of the others the list holds the title and the last sentence of each side that it shows.
- **It holds the messages alone.** `keepProject`, `keepWorkspace`, `keepSession` and `keepRow` name the fields that are written, so a new field of the protocol is left out until someone adds it. Attachments, commands and their output, files, environments, permission requests and questions are not among them, and `protocol.MaskKeys` runs over every file.
- **What waits counts the same after a restart.** The app counts what last waited on a computer that is away, so the copy has to know it too. It says that a session waited, and what a session [reported to need](../bug-fix/2026-12-30-ghost-waiting-input-reconciliation-and-phone-display.md), which is a sentence like its last one. What an open question or permission asks stays out. A session that goes on by itself when its usage limit resets keeps that limit (`UsageLimit`): without it only the failed turn is left, and after a restart it would count as failed and on the badge.
- **What was at work on a computer that is away is so after a restart too** (`copiedList.Working`, `stillWorking`), as it is before one. A kept session itself never runs, so these counted as done after a restart. The list of the active computer does not take it over, since it shows only until that computer answers.
- **Each computer is kept with its projects and the address of their repositories**, without a sign-in in it. A project [lists the sessions of its clones on other computers](2027-01-02-a-project-in-team-by-state.md), and they are found by that address. Without it the sessions of a computer that is away left the page of the project after a restart, and its count in Team, while Activity went on showing them.
- **A computer that the phone reaches only through another one is in the file of that one** (`copiedList.Linked`), with the time of its own last list. It is shown as a link that is being opened (`carried`, as in [A lost connection is not offline yet](../bug-fix/2026-12-29-a-lost-connection-is-not-offline-yet.md)) and does not count as online, until the computer that has the link lists its links. One that is still away then keeps its rows, and one that is not listed is gone from the screen and from the next write.
- **While the app stands on a computer that is not saved, the fleet is kept with the saved one that leads there** (`keepBehind`): the one it is reached through, or the paired one it stands in for. Only `Linked` of that file changes, with the computer the app stands on as one of them, so the own list of the saved one keeps its time.
- **A saved computer is known by who answered there last** (`HostEntry.Answered`). Its `serverId` came only with a connection, so after a restart a computer that is away and saved twice was two computers, with what waits there counted twice.
- **Nothing can be done from a copy.** A session in it has no request, and one of the active computer does not run, so there is nothing to approve. What the user writes goes to the queue for offline messages, as with a lost connection.
- **It is written 15 seconds after a change** and when the app leaves the screen. When the connection drops in between, what the computer said last is written once more, with the time of the drop (`parted`). The timer belongs to the app, not to the effect that sets it: an effect stops its timers when it runs again, and the next change of the list would have ended the write for good.
- **It says how old it is.** The bar over the page reads "Offline copy from 14:05" until the computer has sent the same list or conversation anew. A conversation that was not kept says so, where it showed an empty page before. One that was kept only from some message on says at its top that older messages are on the computer, without a button, as there is nothing to load them from.
- **It is in the system's folder for caches**: `Library/Caches` on iOS, `getCacheDir()` on Android. iCloud, a backup on a computer and Android's backup leave these folders out. iOS encrypts files of an app until the first unlock after a start unless told otherwise, and Android's storage is encrypted by file in the same way.
- **It is deleted** with the computer, when the computer refuses the pairing, when this device may no longer read there, and when the user turns the switch off. A write or a read that was under way at that moment is dropped (`epochs`). A list that no longer names a conversation deletes its messages. Files of computers the app does not know are deleted when it starts.
- **The computer always wins.** The copy shows only where this run of the app has heard nothing, and the rows of a copy leave the conversation before the computer's own are merged into it.

## Alternatives considered

- **A folder of its own for each linked computer**: its ID belongs to the computer that has the link, so removing or revoking that one, and the check for unknown computers, would each have to find the folders that hang on it. In the file of that computer it goes with it.
- **Leave computers that are away out of the count**: it would be the same before and after a restart. What waits there would be out of sight, and [the counts stay while a computer is away](2026-12-27-the-phone-sorts-sessions-by-ledger-status.md).
- **A database**: it would bring search over the copies, which nobody asked for, and make deleting a matter of its vacuum. Whole files are deleted by deleting them.
- **The app's data folder with the attribute that excludes a file from backups**: the system would not take the space back when it runs short, and each file needs the attribute again after it is replaced.
- **A key in the keychain and encryption of our own**: iOS and Android encrypt already, and an own cipher would change the app's answer about encryption in the App Store.
- **Complete protection, readable only while the phone is unlocked**: the app also writes when it leaves the screen, which can be because the phone is being locked, and the write would then fail.
- **Commands and their output too**: they hold file contents and environments, and make most of the size.

- **Put the `serverId` of the last answer in `HostEntry.ServerID`**: no new field. That one says how a host is dialed through another, and `canReuseHost` takes two entries with the same one for the same connection, so connecting to the second entry of a computer would do nothing.

## Consequences

- A computer that was saved before `Answered` existed is recognised after its next connection.

- The system may empty the folder when the phone runs out of space. The app then starts as it did before.
- A key without a known shape and a password that stand in a message are in the copy as they are in the conversation.
- A computer reached over SSH that refuses the sign-in keeps its copy until it is removed, as the refusal there says nothing about a pairing. An error of a proxy that speaks of authentication deletes the copy although the pairing stands, which costs only the copy.
- An offline conversation shows no steps between the messages.
- A request that arrives less than 15 seconds before the app is killed on screen is not in the copy.
- Orders for a team wait only on the active computer and are not kept.
- The switch is the device's own, also when it uses several computers.

## Verification

`TestWaitingOfAnAwayComputerOutlivesTheSwitchAfterARestart`, `TestWaitingOfALinkedAwayComputerOutlivesARestart`, `TestTheLastWordOfALostComputerIsKept` and `TestAReportedNeedIsKept` compare what waits before and after a restart. `TestAProjectKeepsTheSessionsOfAwayComputersAfterARestart` does so for the sessions of a project and for a wait for a reset, on a linked and on a saved computer that are away. `TestWorkOfAnAwayComputerOutlivesARestart` does so for what is at work. `TestAComputerSavedTwiceIsOneAfterARestartWithoutIt` starts without a computer that is saved twice, and `TestWaitingOutlivesARestartThatEntersByAnotherComputer` starts without the paired one and enters by another. `TestPhoneShowsWhatItKept`, `TestACopyWithoutTheFirstMessagesSaysSo`, `TestPhoneForgetsWhatItKept` (switch, removed computer, revoked pairing, unknown computer), `TestOnlyMessagesAreKept` and `TestPhoneCopyLimits`; the scenario `TestKajiMobileOfflineConversation` reads, starts anew without the computer and turns the switch off. The protection of the files was not checked on a real phone.
