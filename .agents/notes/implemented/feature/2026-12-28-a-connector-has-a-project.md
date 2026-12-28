# Agent Note: A connector has a project

Status: implemented

## Problem

A group in Telegram or Discord stays in the project of its chat (see 2026-12-28-a-group-stays-in-its-project.md). What Slack, GitHub, Linear and webhooks send went around that rule: these connectors had no project, and the bot could start work for them anywhere.

## Decision

- Work that comes in through one of these connectors happens only in the project the owner set for the connector. A Slack channel counts as a group. What people write in a message or an issue decides nothing.
- Without a choice, a GitHub event belongs to the project that has its repository as the remote, if exactly one project of the host has it. The repository is a field that GitHub fills in and the connector's secret signs, and nobody who opens an issue can change it. The host has to be the same too, so a repository of that name on another service does not count. With two such projects Kaji does not guess.
- Everything else stays in the bot's own folder. The owner is told once for each connector with its first such event, as an alert on Home and on the phone's Control page, which leads to the connectors of the bot. It ends when a project is chosen or when the owner ticks it off. A bot has one such alert at a time, so that several connectors do not fill the page.
- A group of Telegram, Discord and the other chat services gets the same alert once, when a worker for a project is refused there and none is chosen for the group. Its topics count together. Only the refusal tells that somebody wanted a project, since most of what is said in a group needs none.
- The bot's own folder is a choice as well (`own-folder`), which puts it before the repository and says nothing.
- The project and the instructions belong to the connector and not to a single channel or repository. Such a connector is made for one of them, and there is no list of channels that the owner could choose from.
- They are set where those of a chat are: beside the connector in the app, or with `kaji bot chat-set <connector> --project <project>`. The request is that of a chat, with the ID of the connector as the address, so it asks for the right to manage access. Saving a connector ignores both fields, because that needs a lesser right.
- A person who writes to the Slack app alone is held to nothing, as in the other chat services. Slack says so with `channel_type`; when it is missing, the message counts as one from a channel.
- The mark on the session is the one of a group with the connector's ID, so that workers and Kaji's other tools are held by the same code.

## Alternatives considered

- To leave events alone when no project is set, so that nothing changes for bots of today: an issue in a public repository can be written by anybody.
- To save the default as the connector's project: it would stay when the repository moves to another project, and one connector can serve all repositories of an organization.
- A notice for each event, or in the bot's conversation: the first is noise, and nobody looks at the second when a bot seems to do nothing.

## Consequences

- **A bot that took up Linear, Slack or webhook events in other projects, or GitHub events of a repository without exactly one project, no longer does so until the owner chooses a project for the connector.** The alert and the release note say it.
- `BotConnector.projectId`, `prompt` and `defaultProjectId`, `Bot.held` and the alert kind `bot` are new. The default is named beside the connector only when the connector is made for one repository on github.com. An app from before shows the alert of another computer with the name of the source alone. The app shows the settings only when the daemon has `botConnectorProject`.
- As with groups this is no sandbox: a bot with full access has a shell that reaches further.

## Verification

- `TestConnectorHasAProject` delivers a signed event of each kind with and without a project, starts workers for other projects, tries to set the project by saving the connector, and writes to the Slack app alone.
- `TestRepositoryChoosesTheProject` delivers GitHub events of a repository that one project has, two have, only another service has, and a GitHub of a company has, and follows the notice from the first event to its end. `TestGroupAsksForAProject` does so for groups.
- `TestKajiConnectorProject` has GitHub events delivered to the daemon and follows the alert from Home to the choice of a project in Kaji Desktop, with the phone beside it.
- No account of a service was used.
