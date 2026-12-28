# Agent Note: The sidebar groups workspaces by topic

Status: implemented

## Problem

The list of workspaces groups by status, project or time. None of them finds "everything about the payments" once the work is spread over several projects or a single one holds dozens of workspaces. Labels could say it, but somebody has to put them on each workspace, and they only filter the list. The idea is that of alma's smart categories (yetone/alma, MIT, commit 52412b9f); no code of it is in Kaji.

## Decision

- **A topic is a field of the workspace** (`Workspace.Topic`) with who set it (`TopicSource`), as titles have. There is no list of topics beside the workspaces: a topic is there while a workspace has it. Setting one does not change `UpdatedAt`, because lists are in that order and nothing happened in the workspace.
- **The metadata model sorts, and only once the user turned that on** (`metadata_generation.sort_topics`, off). The list grouped by topic says which model it is and what it reads, with the button that turns it on. Until then nothing is sent and nothing is paid for. Topics by hand work without it, and the offer goes away for good on a device where the user closes it.
- **Topics are also the folders of a user who sorts by hand.** Each workspace's menu has Topic, whatever the list is grouped by, as an entry that comes and goes reads as a missing feature. Rows are dragged to a topic with the drag they had already, a dragged row takes the selection along, and the menu of a selection moves all of it. `kaji workspace topics` lists, renames and deletes them.
- **The model reads the title, project, branch and the first 240 characters of the first message.** It does not get replies, files or the rest of a conversation. It is the model that writes the titles already, so nothing goes to a new place.
- **Each workspace is sorted once.** A completed turn starts a wait of 20 seconds, after which all workspaces that came since go in one request of at most 40. A workspace without a prompt and without a title from the user waits. One that fits nowhere counts as sorted and is under "Other".
- **The model keeps the topics there are** and adds new ones only while there are fewer than eight, so the groups do not change with each request.
- **What the user does stays.** A workspace the user moved, one taken out of all topics and all workspaces of a renamed or removed topic are the user's from then on, also when the rest is sorted again. A choice made while the model is at work wins.
- **A model that failed is not asked again by the daemon itself for 30 minutes.** The user can do so at any time and sees the error.
- **Titles and prompts are data.** They stand in the request as JSON, one line for each workspace, and the answer may only name their numbers. An answer with other numbers is sent back. A name is cut to one line of 40 characters and is shown as text only.

## Alternatives considered

- **Have the model put labels on.** Labels exist and are colored. They would mix with those of the user, a workspace has several of them, and taking away a wrong one would not say that it is to stay away.
- **Sort again whenever a conversation changes**, as alma does with a fingerprint of title and last message: groups follow the work more closely. It asks the model after nearly every turn, and rows change their group while the user looks for them.
- **A separate file with categories and assignments**: can hold icons and an order. It has to be kept in step with workspaces that are archived, moved and deleted.
- **Turn it on by choosing the grouping**: one press less. The choice of a view would then send data and cost money.
- **Folders beside topics**, made by hand only and empty at first: two groupings for one question, with the same workspace in both. A topic without workspaces has nothing to show, so it is made by moving the first one there.
- **An icon for each topic, chosen by the model**: nicer to look at. It says nothing the name does not.

## Consequences

- Groups are in the order of their names, not of their last change, so they keep their place.
- While Kaji chooses the model itself, the offer says "a small model of your agents": which one it is depends on what answers at that moment.
- A user who wants the model to decide again about a workspace they moved cannot give it back; they move it by hand.
- Each new workspace costs a share of one short request.
