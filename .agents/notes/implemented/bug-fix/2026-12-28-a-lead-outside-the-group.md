# Agent Note: A lead who is not in the group

Status: implemented

## Problem

A bot can make a group with `bot_group_create` and name its lead, and so can `kaji bot group create --lead`. When the lead was misspelled or not among the members, the daemon saved the group without one and said nothing. The kickoff message then went to whichever member fitted best, and the bot that had made the group believed its lead was at work.

## Decision

The daemon refuses such a group and says why. Nothing is saved and nobody is woken, so the bot can correct itself with one more call. A lead who is taken out of a group is no mistake: when the group already had that lead, it goes on without one, as before.

## Alternatives considered

- **Save the group and return a warning**: the kickoff message has already gone to the wrong member by then.
- **Add the lead to the members**: a misspelled name cannot be added, and a bot from outside would read along in a group nobody put it into.

## Consequences

- A script that named a lead outside the group and got a group without one now gets an error.
- An older Kaji that sends such a group is refused as well. Its app names only members.

## Verification

`TestALeadHasToBeInTheGroup` in `packages/daemon/automation/bots`.
