# Agent Note: A connector has a project

Status: implemented

## Problem

A group in Telegram or Discord stays in the project of its chat (see 2026-12-28-a-group-stays-in-its-project.md). What Slack, GitHub, Linear and webhooks send went around that rule: these connectors had no project, and the bot could start work for them anywhere.

## Decision

- Work that comes in through one of these connectors happens only in the project the owner set for the connector, or in the bot's own folder when none is set. A Slack channel counts as a group. What else a message, an issue or an event names decides nothing.
- The project and the instructions belong to the connector and not to a single channel or repository. Such a connector is made for one of them, and there is no list of channels that the owner could choose from.
- They are set where those of a chat are: beside the connector in the app, or with `kaji bot chat-set <connector> --project <project>`. The request is that of a chat, with the ID of the connector as the address, so it asks for the right to manage access. Saving a connector ignores both fields, because that needs a lesser right.
- A person who writes to the Slack app alone is held to nothing, as in the other chat services. Slack says so with `channel_type`; when it is missing, the message counts as one from a channel.
- The mark on the session is the one of a group with the connector's ID, so that workers and Kaji's other tools are held by the same code.

## Alternatives considered

- To leave events alone when no project is set, so that nothing changes for bots of today: an issue in a public repository can be written by anybody.
- The repository of a GitHub event as the project: the text of an event would then choose where the work happens.

## Consequences

- **A bot that took up GitHub, Linear, Slack or webhook events in other projects no longer does so until the owner chooses a project for the connector.** The release note says it.
- `BotConnector.projectId` and `BotConnector.prompt` are new, and the app shows the settings only when the daemon has `botConnectorProject`.
- As with groups this is no sandbox: a bot with full access has a shell that reaches further.

## Verification

- `TestConnectorHasAProject` delivers a signed event of each kind with and without a project, starts workers for other projects, tries to set the project by saving the connector, and writes to the Slack app alone.
- `TestKajiPluginChats` sets the project of a GitHub connector in Kaji Desktop.
- No account of a service was used.
