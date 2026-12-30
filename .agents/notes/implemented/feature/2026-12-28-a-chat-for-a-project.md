# Agent Note: A chat for a project

Status: implemented

## Problem

A bot answered every chat from its own folder with the same instructions. A group about one project had to name the project each time, and the owner could not say "short answers here" for one chat without changing the bot everywhere.

## Decision

- Each chat of a connector can have a project and instructions of up to 8000 characters. The owner sets them beside the chat under Connectors, on the computer and on the phone, or with `kaji bot chat-set <chat> --project <project> --prompt "<instructions>"`. Nobody can set them from the chat, and the daemon asks for the right to manage access, since outsiders then ask in that folder.
- In a project the session works in the folder of the project itself. It is told the project's ID and to change files through a worker, which gets a worktree of its own. The access mode of the bot stays as it is, so a bot that asks before a change still asks.
- The files of the chat lie in `.kaji/uploads/chat/` of the project, beside other attachments, which Kaji keeps out of git. The bot sends files only from its `outbox`, and this folder is opened from the folder of the project, so a link committed to the repository cannot lead it elsewhere.
- The session belongs to no workspace, so it does not get the saved secrets of the project. They are masked all the same in what goes to the chat, because the bot can find them in files. They are looked up by the project, with those of all its workspaces, since it may have no workspace, or none that can be read. The same counts for all that such a session records and for all that the daemon tells of it: the conversation, notifications, requests and the events for webhooks and control centers. `sessionRedactor` in the server decides it for every one of them.
- Each session keeps a mark of the settings it began with. When they change, the next message begins a new conversation, and `/continue` cannot go back to one from before, whose folder and instructions the owner has taken away since.
- A topic of a Telegram group has the settings of the group until it gets its own. When the project is removed from Kaji, the bot answers from its own folder again.

## Alternatives considered

- A worktree for each chat: most messages are questions, and a worktree for each group would stay behind on the disk. Changes get one through the worker.
- The chat's session in a workspace of the project: it would get the secrets of the project in its environment, for people who only may ask.
- The instructions in front of each message: they would count for a conversation that goes on, but stand beside the words of outsiders instead of with the owner's.

## Consequences

- `BotChat.projectId`, `BotChat.prompt` and `bot.chat.set.request` are new, and the app shows the settings only when the daemon has `botChatSettings`.
- Whoever may ask in such a chat can read through the bot what is in the project.

## Verification

- `packages/daemon/automation/bots/chat_setup_test.go` sends messages and files through the local server that answers as Telegram, before, with and without a project, and tries wrong settings, a topic, a saved secret and an outbox that leads out of the project.
- `TestKajiPluginChats` sets both in Kaji Desktop and waits for the answer from the project.
- `packages/daemon/server/project_chat_secrets_test.go` looks for a secret of the project in what the daemon says of such a session, and `packages/daemon/system/secrets/unreadable_test.go` covers projects without a workspace and with a damaged one.
- No account of a chat service was used.
