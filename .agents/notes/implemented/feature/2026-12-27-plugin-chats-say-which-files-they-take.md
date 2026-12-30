# Agent Note: Plugin chats fetch files when they are needed and say which ones they take

Status: implemented

## Problem

The plugin of a chat service had to save every file before it told Kaji about the message, also for chats that nobody allowed. In the other direction it got every file up to 20 MB, although many services take only pictures or small files, and the chat was told "Could not send" without a reason.

## Decision

- A file of a `chat.message` may have a `ref` of the plugin's own instead of a `path`. Kaji asks for it with `chat.fetch_file` when the message is going to be answered, and reads the place that the plugin names. That place must be inside the plugin's data directory, as before. A `size` over 20 MB is refused without a question.
- The manifest may name `chat.fileTypes` (`image/png`, `image/*`) and `chat.maxFileSize`. What does not fit never reaches the plugin. A manifest without them takes everything, as before.
- The type of a file goes by what it holds. The standard library knows few types, so `github.com/gabriel-vasile/mimetype` tells it (MIT, pure Go, already in the module graph).
- The chat is told why a file stays here: its size, its kind, or nothing when the reason is not known. This holds for every chat service, not only for plugins.

## Alternatives considered

- **An address instead of a file**: Kaji would fetch what a stranger named, with the network of the user's computer. The plugin knows the service and its keys, and fetches it itself.
- **Marks for picture, video and voice in what is sent**: the type of the file says it already. Only a voice message that comes in is marked, since it becomes text.
- **Send a voice message**: the bots have no voice in chats. A sound file is sent as a file.

## Consequences

- A plugin that is written for the older protocol works without a change, and one that uses `ref` needs this version of Kaji.
- A bot is told what a chat takes only after it tried.

## Verification required

- `TestPluginChatFetchesFilesWhenTheyAreRead` and `TestPluginChatNamesTheFilesItTakes` in `packages/daemon/plugins`, with a real plugin process.
- `TestPluginChatSaysWhyAFileStaysHere` in `packages/daemon/automation/bots`.
- No real chat service was used.
