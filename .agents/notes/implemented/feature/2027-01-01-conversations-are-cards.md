# Agent Note: The sidebar shows conversations as cards

Status: implemented

## Problem

The sidebar of Kaji Desktop gave a conversation one line of 30 points: a dot, a title cut after about 14 Chinese characters, and a time. What an agent asked for, what it worked on, who it was and in which project it ran were seen only after the conversation was opened. With a dozen agents at work the list was rows that look alike. On 2027-01-01 the user called it ugly and asked for conversations as cards.

## Decision

`card` in `apps/internal/ui/desktop/sidebar/conversation_card.go` draws a conversation in the list of all tasks, below a project and in the overview.

- **It says the one thing that matters in its state** (`cardSays`): the command, file or question while it waits for the user, the error after a failure, the prompt while it works, and otherwise the last reply. A command stands as it is written and not as Markdown.
- **The state has a word and a shape beside its color**, in the place where a conversation at rest names its model. The state no longer depends on the color of a dot.
- **The title has the whole width and two lines.** The agent's mark and the time stand above it.
- **The last line is the place**: computer, project and branch, with the changed lines. A branch or a name that Kaji made up, or that repeats the project or the title, is left out. So is every branch while the list hides branches.
- **A card keeps its height while its state changes.** The first and the last line have a fixed height, as the list holds still under the pointer and a card that grows would move the ones below it.
- **The button for the menu takes the place of the time** under the pointer. The right click opens the same menu.
- **A group begins with five conversations** in place of three.
- **A workspace is the card of its conversation** (`workspaceCard` in `workspace_card.go`), as most conversations are seen through their workspace: of the six that the user had that day, five belonged to another agent's session and stood nowhere else. Selection, dragging, keys, nesting, Snooze and Done work on the card as on the row. Its state is that of the whole workspace, and its words come from the session that caused it (`spokesman`), which may be a subagent.
- **A workspace has one name in the sidebar and in Session Fleet** (`TaskTitle` in `apps/internal/ui/sidebar/task_title.go`): the one the user chose, else the title of its newest conversation, else its branch. Fleet showed the branch, so every workspace in the folder of a repository was called `main`.
- **A workspace whose conversations are all archived is the card of the last one.** The lists of the app have no archived conversations, so the card asks for it once it is on show (`ReadLastConversation` in `apps/internal/state/last_conversation.go`). A press opens that conversation as it was, from where it can be restored. A workspace that never had one is a card that says so.
- **A workspace stays one line** in the archive, among the results of a search, and above the conversations of a project that lists them.
- **A press, Enter and the number keys open the conversation on the card** (`openCard`), or the one that waits for the user. A row still opens what the workspace had on screen last.
- **No conversation stands in the list twice.** "Running" and "Recent" leave out those that an open section shows (`carriedSessions`), and have them again when the section folds. "Needs you" and "Pinned" keep theirs, as they are the short list to look at first.
- **A card keeps its conversation while the list holds still.** Two conversations of one workspace take turns as its newest. Under the pointer the card would take the other one from the list above, which still shows it, and its own would stand nowhere (`heldSummary`). An archived conversation gives way at once.
- **Words that repeat the title are left out** (`repeatsTitle`), as Kaji makes titles of the prompt. The last reply takes their place.
- **A rewind takes the last words back.** The daemon kept those of the removed turns in `LastUserText` and `LastAssistantText`, which a card would go on saying.
- **A side chat never stands for its workspace.** The row took its title from one when it was the newest session.

## Alternatives considered

- **Show it in the card beside a row only**, as [the details card](2026-12-26-details-card-of-a-sidebar-row.md) does for workspaces: twice as many rows fit. It needs the pointer on each row in turn, so nobody sees at a glance who waits for what. That note turned several lines per row down for the length of the list. The card beside a row stays, as it has the whole title, the comment and five lines of the last reply.
- **Cards for the conversations at the top only, and rows for workspaces**: the first version. With real data nearly the whole list was still rows with cut titles.
- **A row for a workspace without a conversation in the lists**: this was the decision for a few hours, as such a workspace has little to say. The list of the user had eleven workspaces and one of them a conversation, since the others had theirs archived, so it was ten rows named after the number that Kaji gives a branch.
- **The last conversation in the record of its workspace**: no question per card. It would change the wire format and the directory of each client for the sake of one list, and a daemon that is older than the app would leave the numbers.
- **Answer a permission on the card**: one press less. A command is cut after two lines there, and nobody should allow what they cannot read in full.
- **Cards of one height**: a more even list. It either cuts the title to one line or leaves a gap below most of them.
- **Tabs for conversations and projects**: neither would stand below the other. Labels, filters, the selection and the keys work on one list today.

## Consequences

- About seven conversations fit into a window of 900 points, where twenty rows did. A project with many workspaces is long. Its heading folds it in one press.
- A card reads its session and workspace again with each change of the lists. Only the conversations on show have one.
- A conversation of another computer shows its project once that computer has sent its projects.

## Verification

`TestAConversationCardSaysWhatGoesOn` reads the cards of both lists in each state. `TestAConversationCardKeepsItsHeight` measures one while its conversation works and asks. `TestConversationsHoldStillAndStayTrue` and `TestOverviewHoldsStillAndStaysTrue` keep the cards in their place under the pointer. `TestAWorkspaceIsTheCardOfItsConversation` covers what the cards of workspaces say and open, and that no conversation stands in the list twice. `TestACardKeepsTheTitleOfAnArchivedConversation` and the scenario `ArchivedConversationKeepsItsCard` cover a workspace whose conversation is archived, the second with a daemon and an app that starts afterwards. `TestTheKeysOpenTheConversationOnTheCard` covers the keys. `TestTheCardOfAWorkspaceKeepsItsConversationUnderThePointer` and `TestAProjectThatListsItsConversationsTakesThemAtOnce` check the same under the pointer, and `TestACardAsksForTheConversationThatItOpens` that the words of a card belong to what a press opens. The look was checked in light and dark in a browser with the projects, workspaces and sessions of a daemon in daily use.
