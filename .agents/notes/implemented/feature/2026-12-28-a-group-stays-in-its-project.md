# Agent Note: A group stays in its project

Status: implemented

## Problem

The owner can give a chat a project (see 2026-12-28-a-chat-for-a-project), but that only chose where the bot answers. `bot_spawn_worker` took any project or folder, and the other tools of Kaji started sessions, schedules, workflows and board cards anywhere and read and steered every session. With a bot that acts without asking, somebody in a group could get work done in a project that the owner never named for that group.

## Decision

- Work that is asked for in a group happens only in the project of that chat, or in the bot's own folder when none is set. A topic has the project of its group until it gets its own. A person alone with the bot can name any project, as before.
- The daemon marks the session with the address of the group (`kaji.bot_group_chat`) before each message is given to it, and a worker takes the mark over. The mark is read from the session at each call, so nothing that the model says decides, and a connection that is open already is held to it too.
- A worker is compared with what is set for the chat now, not with what was set when the conversation began. Paths are compared after following links and `..`. What then goes on is the project the owner chose and never the path of the model. The worker must be of the same bot, since another one can have a wider access mode.
- The parent of such a worker is the session of the chat, not the bot's conversation with the owner. A parent gets the report as a message and acts on it with its own tools, so the words of a worker could otherwise start work anywhere.
- Every other tool of Kaji is refused unless it is in `groupChatTools`: those for the bot's own conversation, memory and items, the browser, and Git and pull requests in the session's own folder. A list of what is allowed also holds back tools that are added later. Tools that only read are held back too when they show other projects or sessions.
- A chat counts as a group as soon as the service says that it is not private, also when the group has no name.

## Alternatives considered

- Checks in each tool that starts something: there are about 150 tools, and a new one would be open until somebody thinks of it.
- To hold every chat to its project: the owner writes to the bot alone to have work done in any project.
- A command in the chat that chooses the project: it stays a setting of the owner.

## Consequences

- **This is no sandbox.** It limits Kaji's own tools. A bot with full access has a shell without questions, and that shell reaches every file of the user and the `kaji` command, whatever the chat is set to. With automatic access a review decides instead of the owner. For a group that must not get further, the bot has to ask before it acts.
- When a worker is refused because no project is chosen for the group, the owner gets one alert about it (see 2026-12-28-a-connector-has-a-project.md).
- In a group a bot no longer says what other sessions do, and it cannot message other bots there.
- What the bot writes in its memory and items in a group is read by its other sessions, as before. It reaches them as notes and starts no turn by itself.
- The setting that approves requests of low risk by itself does not count for chats: `SessionDispatched` leaves out every session with a bot role, which the workers have too.
- What comes through the connectors for GitHub, Slack, Linear and webhooks is held in the same way, see 2026-12-28-a-connector-has-a-project.md.

## Verification

- `packages/daemon/automation/bots/group_chat_test.go` writes as a person in a group, in a topic and alone through the local server that answers as Telegram, and starts workers with other projects, folders, links and `..`, with and without a project, for another bot, and from a worker, and looks at who hears the report.
- `packages/daemon/agents/mcp/group_chat_test.go` calls the tools over MCP for a session that becomes one of a group while the connection is open.
