# Agent Note: A deleted bot leaves its groups

Status: implemented

## Problem

Deleting a bot removed the bot and what belongs to it, but not its place in the groups it was a member of. The group kept its ID, and `UpsertGroup` looks up every member of a group it saves. From then on each change to that group, such as a new name, another member or another lead, was refused with `bot "bot-…" not found`. The apps show only members that exist, so nobody could take the missing one out there. Its session in the group also stayed open.

## Decision

- **`DeleteBot` takes the bot out of every group.** The group loses it as a member and as the lead, its session in the group is archived, `GROUP.md` is written again and the apps are told of the changed group.
- **`UpsertGroup` drops a member that was in the stored group and does not exist any more.** This repairs groups that lost a bot before this change. An ID that the group did not have is still refused, so a misspelled member is not passed over.
- **A group stays when its last member is deleted**, with its messages and files. Somebody can join it again, or its owner deletes it.

## Alternatives considered

- **Repair the stored groups once at the start of the daemon**: one more migration to keep, for something that the next save of the group does by itself.
- **Drop every member that is not found**: simpler, but `kaji bot group create` and a bot that makes a group would no longer hear of a misspelled member, which [a lead outside the group](2026-12-28-a-lead-outside-the-group.md) refuses for the same reason.
- **Delete a group with its last member**: the conversation and the shared files would go with a bot, which nobody asked for.

## Consequences

- An app that changes a group from a copy it read before the bot was deleted is refused once, until the changed group reaches it.
- If a group cannot be saved while a bot is deleted, the bot is gone all the same and the daemon writes a warning. The next change of the group repairs it.

## Verification

`packages/daemon/automation/bots/deleted_member_test.go`.
