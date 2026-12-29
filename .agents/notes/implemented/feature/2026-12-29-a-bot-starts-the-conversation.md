# Agent Note: A bot starts the conversation

Status: implemented

## Problem

A phone offered a provider as the recipient of a new conversation. Desktop started a project task with its own model picker. Neither path told the host which member of the team was responsible. Even when both devices used the same computer, the task lacked the bot's instructions and memory.

## Decision

Team comes first on both devices. A host that advertises BotSessions accepts an explicit request to ensure a primary bot. It serializes the choice with a manual change of primary. A new Kaji bot asks before acting and has no periodic look around. A person's existing primary keeps its identity and settings. Listing bots alone never writes anything.

A conversation without a project uses the bot's own chat. For a project the client saves the bot ID with the dispatch or queued first message. The daemon reads the bot's settings and memory after checking the creation receipt. A new session carries the bot's identity and tools into the checkout, leaving its home thread alone. Later messages address the session they came from.

A project can name one existing group as its team. Its lead takes new requests unless the sender chooses a member. The host resolves the team again at dispatch, checks membership and adds the group memory to the session. Board assignments and delegated work keep the same project boundary. A project without a team keeps the computer's primary bot. A group whose last bot was deleted counts as none, and while bots are switched off a board starts its cards without the team.

The group shows one task per workspace. Only sessions tagged with that group count. An idle delivery awaiting review can be accepted there. A card, a Studio run or delegated work keeps its existing review process.

## Alternatives considered

- Reusing the home session for every task would put unrelated checkouts in one transcript.
- Choosing the first existing team member would give a specialist the primary role without the owner's choice.
- Copying a bot's memory into a queued request would persist private context on the client and make a retry depend on a changing prompt.

## Consequences

Bot identity belongs to the connected computer. Automatic placement on another computer and parallel model comparisons keep their own dispatch paths. A host without the capability keeps its provider picker. A request that already names a bot fails on an incompatible host.

Changing the group does not rewrite a conversation. Memory belongs to the group and follows it when the owner links it to another project.

## Verification

TestPhoneBotSessions covers simultaneous joins, an owner change, a project and a second conversation in it. TestProjectSessionUsesBotContext checks instructions, tools and paused bots. TestSessionRecipientStaysWithReceipt checks recovery after changing recipients. MobileNewTask and HomeTriage check the bot identity on the host after sending from each layout.

TestProjectTeamBoundary checks project ownership and member access. TestProjectTeamBoardAndWorker follows a board assignment into delegated work. TestProjectTeamWithoutBots and TestProjectTeamBoardFollowsTheLead check what happens without a bot to lead. TestProjectTeamDispatch and TestProjectTeamPhone cover recipient changes. TestProjectTeamTasks checks which deliveries can be accepted. BotGroupChatVisual links a project and accepts a delivery from the group.
