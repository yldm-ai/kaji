# Agent Note: The quick task panel shows the answer

Status: implemented

## Problem

The quick task panel started a task and closed. A short question from another app therefore ended in Kaji's window: the user had to go there, find the session and read it, which is what the panel was meant to spare them.

## Decision

After sending, the panel becomes the conversation of that session: the question, the answer as it comes, and a composer for the next question. "Open in Kaji" shows the session in the window and gives the panel back to the next task; the plus button does the latter without leaving the app the user is in.

- **Questions and answers only**: thinking and tool calls are left out, and the call at work stands beside the spinner. The panel is for reading an answer, and the details of a step open in dialogs of the window behind it.
- **Approvals and questions stay in Kaji**: the panel says that the agent waits, and the button leads to its cards. One place decides what an agent may do.
- **The panel counts as on screen**: the session in it is the focused one for the daemon, so no notification reports an answer the user is reading, and an answer that arrives while it shows is marked as read.
- **It keeps the conversation when it hides**: it hides as soon as another window has the focus, so the key brings back the same answer until the user opens it in Kaji or starts a new task.
- **Several sessions, or another computer**: such a task has no one answer the panel could show, so the panel hides as before.

## Alternatives considered

- **A window of its own with the whole chat pane**: it has menus, dialogs and panes that belong to the window, and would be a second Kaji to keep in step.
- **Close the conversation when the panel hides**: a look at another window would lose the answer.
- **Approve in the panel**: a press meant for the app below could then allow a command.

## Consequences

- A session has a second place where the user can write to it. Both show the same timeline, and the daemon queues what is sent while the agent works.
- The panel follows the app's computer: after a switch to another one it shows the dispatch bar.

## Verification

`TestKajiQuickTask` sends from the panel, reads the answer, asks once more, sees that the agent waits, hides and shows the panel, opens the task in Kaji and starts a new one. `TestQuickAnswerBelongsToItsHostAndSession` and `TestQuickAnswerRows` cover the state.
