# Agent Note: A first team in one tap

Status: implemented

## Problem

The host makes the primary bot by itself ([The primary bot starts with an agent of the host](../bug-fix/2026-12-29-the-primary-bot-starts-with-an-agent-of-the-host.md)), so the empty state of the Team screen, which offers a new bot, is not seen on a new computer. The screen showed one bot, on the phone above a blank page, and nothing led to a team.

## Decision

- While the only bot is the primary one and there is no group, the Team screen of the desktop and the Team tab of the phone offer a starter team. The empty state does not: it also shows while the bots are still being read, and a press there would add a team that the host may already have.
- On both layouts Team has the projects first and the company, with this offer, below them on the same page. On the phone its people, bots, groups, orders and operations have no other entry, and on the desktop the sidebar leads to a bot but not to this offer, so a page of the projects alone would leave them out of reach. The desktop has "New bot" and "New bot group" beside the heading of the bots, because the header is about the projects.
- One press makes bots from the templates for bug investigation, pull request review and daily standup notes, and a group with them that the primary bot leads.
- The bots run on the provider and model of the primary bot, and do not look around. Their schedules start paused, as those of every template do.
- Only a device that may write to the workspace is offered it.
- A failure is shown and keeps the bots made before it. The offer is gone with the first of them, and a group or another bot is added by hand.

## Alternatives considered

- Making the team on the host together with the primary bot. It would fill every existing and new host with bots, schedules and connectors that nobody asked for, and a deleted bot would have to stay deleted.
- A request of its own on the host that makes all of them or none. It changes the protocol for a case that the existing requests cover, and an older host could not answer it.

## Consequences

- A team gets four bots with their folders, paused schedules and disabled connectors from one press, and each is removed by hand.

## Verification

`apps/internal/uitest/automation/starter_team.go`, run by the desktop and the phone as `TestKajiStarterTeam`.
