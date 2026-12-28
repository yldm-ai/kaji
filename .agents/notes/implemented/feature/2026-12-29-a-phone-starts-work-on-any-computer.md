# Agent Note: A phone starts work on any computer

Status: implemented

## Problem

A phone that is connected to one computer sees the whole fleet: every session is listed and opens from anywhere. The app still asked the user to think of one computer as the current one. The control page named it at the top, and a press there switched to another one. A new conversation ran on the current computer, or on one that Kaji chose, so running it on a particular computer meant switching the whole app there first, which also changed the projects, the spaces and the usage that the other pages showed.

## Decision

- The top of the control page counts the computers that are online, and a press opens the computers page. While nothing answers it says that the app is connecting or offline.
- A new conversation has a "Runs on" choice, with "Automatic" first and the computers that are online below. A computer that is chosen counts for that one task: the next one is automatic again, and the persisted setting does not change. The page of a computer starts a conversation there with the same choice.
- The app stays where it is. It asks the active daemon to create the workspace with a placement, as for an automatic task, and names the computer with a rule: `protocol.OnlyOn(serverId)` selects the label `kaji/host` and tolerates every taint. Each daemon reports `kaji/host=<serverId>` about itself, set after its configured labels, so a configuration cannot pass one computer off as another. The prefix keeps it apart from a label `host` that a user gave a computer, which goes on working. No request type is new.
- The choice needs a repository, because the other computer works in its own clone. For a plain folder the sheet says so and offers this computer only.
- A bot and its memory belong to one computer, see [a bot starts the conversation](2026-12-29-a-bot-starts-the-conversation.md). So the team's primary bot is offered while the work stays on the active computer, and the providers once it runs elsewhere or Kaji chooses, as on the desktop. Opening a conversation with a certain bot sets "Runs on" to its computer.
- The label is left out where `kaji cluster` lists a computer's labels, which are the ones the user has set.

## Alternatives considered

- Switching the app to the computer, then creating the workspace there. That is what the user did by hand, and it moves every page.
- A field with a host ID in the create request. A connected host has a different ID on each daemon, and the scheduler, its reasons for refusing a host and its record of the decision already work on labels.
- Sending the request to the other daemon directly. The phone has a session with it, but the project may not exist there; a placement clones it first, see [placement clones missing projects](2026-12-26-placement-clones-missing-projects.md).

## Consequences

- A computer with an older daemon has no `kaji/host` label and refuses such a task for its labels until it is updated.
- A chosen computer that is full or paused refuses the task with its reason instead of passing it to another one.
- The project list still is that of the active computer, so its page keeps "Switch to this computer" until the projects of the whole fleet are listed.

## Verification

- `TestWorkForOneHost`: the chosen computer takes the work in spite of its taints and labels, another one does not.
- `TestHomeSendsATaskToAChosenComputer`: the choice counts for one task, comes back with a restored one, and leaves the automatic setting alone.
- `TestKajiPhoneSendsToAChosenComputer`: from a phone connected to an idle laptop, two conversations start on the busier build server, one chosen in the new conversation and one from its page, and none on the laptop.
- `TestControlCountsTheComputers` and `TestKajiMobileFleetFromHeader` cover the top of the control page.
