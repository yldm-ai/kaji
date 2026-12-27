# Agent Note: A task that was not sent is kept

Status: implemented

## Problem

What is written to a session is kept as a draft, also while the app is closed. What is written for a team was not: the message to a bot or a group, the task for a worker of a bot, the order for a department of the company, and what goes to everyone lived only as long as the app or its page did. A phone ends an app that is not in front whenever it likes, so a look into another app could cost a long task.

## Decision

- **They use the drafts that sessions have** (`kaji.composerDrafts`), for each computer apart, with keys of their own. `ChatUXState.KeepDraft` ties a field to such a key. A text ends there when it is sent or taken away, and one that the computer refused comes back.
- **A text belongs to who it is for.** Each bot and each group has its own, also for the task of a worker. An order stays with its project, department and floor, as it did within one run of the app. Its text and its criteria are kept. The commands for its checks are not, since the form offers those of the last missions.
- **The phone opens with it.** Its page for new work asks who the work is for first. It remembers for whom of the company an unsent text was, and starts there when it is opened without a target.
- **Two windows do not undo each other.** The office writes only a text that changed in its own window.

## Alternatives considered

- **Save an unsent order as a plan**: plans are orders the user put aside on purpose, in a list they look through. A half sentence does not belong there.
- **Keep the whole form**: the team size, the budget and who leads depend on the company as it was then, and the form fills them from its settings.

## Consequences

- A draft of a bot that was deleted stays in the storage, unseen.
- When the phone does not know the person yet as the page opens, the page starts with a session. The text shows when that person is chosen.
- The commission of the map in the world view is not kept.

## Verification

`TestKeepDraft` in `state`, `TestUnsentTextsOutliveTheApp` in `desktop/screens`, `TestOfficeKeepsAnUnsentOrder` in `office` and `TestComposeOpensWithWhatWasNotSent` in `mobile/pages`. The last three start the app a second time with what the first one stored.
