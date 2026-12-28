# Agent Note: A bot made in a group joins it

Status: implemented

## Problem

The members of a bot group have a button for a new bot. It opened the same dialog as the list of bots, and after creating one Kaji went to the new bot's page. The bot was not in the group, and the group was gone from the screen. The list of members also did not say which model answers for whom, although that is what one chooses members by.

## Decision

- The dialog remembers the group it was opened from (`OpenNewGroupBot`). The bot, whether from a template, from scratch or imported, joins that group, and the group stays open.
- Opening the dialog anywhere else forgets the group, and only a bot made while the dialog is open can join.
- Each member shows its coding agent, and its model when one is chosen.
- On the phone a message shows beside the name what it was written with, and a running turn what it is written with, as the desktop already did for messages. It comes from the message or the session and not from the bot, whose model may have changed since. A message from before messages kept it shows nothing. Where there is no room, the model gives way before the name.

## Alternatives considered

- **Asking in the dialog whether the bot is to join**: the button stands among the members, so the answer is known.
- **Going to the new bot and offering the way back**: the group's setup would be interrupted for every member.

## Consequences

- A bot whose name a member already has is created but cannot join, as names in a group are distinct. The host's message says so, and the bot is in the list.

## Verification

`TestBotMadeInAGroupJoinsIt`, `TestGroupOnThePhoneNamesTheModel`, and the scenarios of bots and of work on the phone, which make a bot from the members of a group.
