# Agent Note: Plugins connect bots to chat services

Status: implemented

## Problem

A bot answers in Telegram, Discord, Feishu, Lark and DingTalk. Whoever uses another service, such as QQ, WeCom or a chat server of a company, had to wait for Kaji to learn it. Plugins could already add providers, tools, hooks and tunnels, but no chats.

## Decision

- `chat: {service: QQ}` in the manifest declares that the server process brings chat messages. A process without it has them refused. The app and `kaji plugin install` say so when the plugin is installed, and its details show it.
- `chat.message` brings a message, `chat.send`, `chat.send_file` and `chat.typing` go back, over the pipe that the plugin has anyway.
- A bot gets a connector of the new kind `plugin`, which names the plugin in `appId` and has no secret. Behind it is the same `chatapp.App` that the built-in services implement, so sessions, files, the outbox, voice messages, `/new` and approvals work through the same code, and a chat has the rights that a stranger in Telegram has: its words are marked as untrusted, its session is not the private one of the bot, and the permission mode of the bot holds.
- Nothing gets in by itself. Who Can Ask holds one chat of one plugin, `<plugin ID>:<chat ID>`, and never `*`. A chat that is not allowed gets no answer and is listed in the settings of the bot with its name, its own ID and the name of the plugin. The chat is allowed and not the person, because Kaji has only the plugin's word for who wrote.
- What a plugin says is data. Names are cut to one short line without brackets, IDs may not hold spaces or invisible characters, and the prompt names the service "Plugin chat", because the name that the plugin gives stands nowhere in the instructions of the bot.
- Files are read through `os.Root` from the data directory of the plugin only, and then go the way of all files from chats: 20 MB, ten in a message, the type from what they hold.
- Floods stop in three places. At most 64 messages of a plugin wait for a bot, 8 of them from one chat. A chat has 60 messages a minute, and hears once that it was too much. News about strangers reaches the clients at most about three times a second.
- Switching the plugin off drops what waits and refuses what its process still sends while it stops, and the bot's run ends. The connector and the allowed chats stay, with the reason why nothing arrives. Removing the plugin also switches the connector off, so that another plugin under the same ID receives nothing until the user switches it on. A list of plugins that cannot be read is no reason to do either.

## Alternatives considered

- A webhook connector for the plugin: it needs a secret in the plugin's settings and an address, knows no chats, and its answers would need a second way out.
- Rights for people in a chat, as for the other services: the plugin would vouch for them, and one that mixes up two people would let the wrong one in. A chat is what the plugin must know rightly to answer at all.
- MCP servers as channels: the process of an MCP server belongs to a session, and a chat needs one that lives without.
- One bot per plugin: two teams with a bot each would need the plugin twice. Every bot with a connector sees the chats, and answers those that it was allowed.
- Deleting the connector and its chats with the plugin: whoever reinstalls a plugin would have to allow all chats again without having been told.

## Consequences

- Plugins are programs with the rights of the user, as before. These limits protect against what people write through a plugin, not against the plugin itself.
- A plugin that is installed over another one with the same ID, without removing that one first, is an update and keeps the connector.
- A chat that two bots allow gets two answers.
- Older clients show the connector as `plugin`, without its reason for not receiving anything, and can switch and delete it. An older daemon ignores the connector.
- No plugin for a service comes with Kaji.

## Verification required

- `packages/daemon/plugins/chats_test.go` runs a plugin process: a file outside its directory, a symlink, a flood in one chat, a reload in the middle, and switching off and removing.
- `packages/daemon/automation/bots/chat_plugins_test.go` runs real sessions: a chat that nobody allowed, the same ID from another plugin, names and IDs that try to write instructions, a removed plugin that comes back under its ID, and floods.
- `TestBotPluginConnector` does the same steps with the command line.
- No plugin for a real service was tried.
