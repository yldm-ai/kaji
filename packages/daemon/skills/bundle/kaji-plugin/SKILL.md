---
name: kaji-plugin
description: Write, install, and debug Kaji plugins that add slash commands, lifecycle hooks, panels, themes, and chat services for bots. Use when the user wants to create or change a Kaji plugin or automate something with plugin hooks.
user-invocable: true
---

# Kaji Plugins

A Kaji plugin is a directory with a manifest and optional scripts. The daemon registers it with `kaji plugin add <dir>` and lists plugins with `kaji plugin ls`.

## Manifest

Put `kaji-plugin.yaml` (or `plugin.yaml`) at the plugin root. `paseo-plugin.json` and `manifest.json` are also read for compatibility.

```yaml
id: release-notes
name: Release Notes
version: 1.0.0
description: Drafts release notes from the current branch
author: Your Name
commands:
  - name: notes
    description: Draft release notes for this branch
    argsHint: "<version>"
    template: "Draft release notes for version {{args}} from the commits on this branch."
  - name: changelog
    description: Print the changelog section for a version
    argsHint: "<version>"
    exec: scripts/changelog.sh
hooks:
  onWorktreeCreate: hooks/setup.sh
metadata:
  kind: command
```

- `commands` become slash commands in the composer. `template` expands `{{args}}` into the prompt sent to the session. `exec` runs a script; its stdout becomes the prompt when there is no template.
- `hooks` maps a lifecycle hook to a script. A script at `hooks/<hookName>.sh` (or `.js`, `.mjs`, `.py`) is discovered without a manifest entry. The daemon runs `onWorktreeCreate` after it creates a worktree.

## Script contract

- `.sh` runs with `/bin/sh`, `.js`/`.mjs`/`.cjs` with `node`, `.py` with `python3`; anything else must be executable.
- The working directory is the workspace (or the plugin directory when there is none).
- Environment: `KAJI_PLUGIN_ID`, `KAJI_PLUGIN_DIR`, `KAJI_HOOK`, `KAJI_CWD`, `KAJI_ARGS`.
- A JSON payload arrives on stdin (for commands: `command`, `args`, `cwd`; for `onWorktreeCreate`: `repoRoot`, `worktreeDir`, `branch`, `baseBranch`).
- Scripts must finish within 15 seconds. Script paths must stay inside the plugin directory.

## Chat services for bots

A plugin with a server process can connect a chat service that Kaji does not know itself, so that bots answer there. Declare it in the manifest. Without this, every chat message of the plugin is refused.

```yaml
server:
  command: ["node", "server.mjs"]
chat:
  service: QQ
  fileTypes: ["image/*", "application/pdf"]   # optional: what can be sent there, all by default
  maxFileSize: 10485760                       # optional, in bytes; Kaji sends at most 20 MB
```

The process speaks one JSON object per line on stdin and stdout. After it sent `ready`, it brings a message with:

```json
{"type": "chat.message", "requestId": "1", "chatMessage": {"chat": {"id": "g42", "name": "Team"}, "group": true, "thread": "", "id": "m1", "from": {"name": "Ann"}, "text": "What is new?", "files": [{"path": "in/photo.jpg", "name": "photo.jpg", "mimeType": "image/jpeg"}]}}
```

- `chat.id` and `id` are required, must stay the same for the same chat and message, and hold no spaces. In a group, bring only what is meant for the bot, such as a mention.
- Leave the files of the service where they are and name each with a `ref` of your own, such as `{"ref": "file-123", "name": "photo.jpg", "mimeType": "image/jpeg", "size": 48213}`. Kaji asks for it with `chat.fetch_file` only when the message is going to be answered, so nothing is fetched for a chat that is not allowed. A file that is there already can have a `path` instead.
- Files are read from `KAJI_PLUGIN_DATA_DIR` only, right after your answer or the message. Remove them after an hour or so. Set `voice` for a voice message, and `text` for what the service understood of it. Pictures, videos and other files need no mark.
- Kaji answers `chat.message.result` or `chat.message.error`. It does not say whether the chat may ask. A person allows each chat in the settings of the bot, by its ID.

Kaji sends these, and each but `chat.typing` needs a `result` or an `error` with its `requestId`:

- `chat.send` with `chatId`, `threadId`, `replyTo` and `text` of any length. Split it as the service needs.
- `chat.send_file` with `path`, `name`, `mimeType` and `size` instead of `text`. The file is gone after the answer.
- `chat.fetch_file` with `chatId`, `threadId`, `messageId` and the `ref` of a file. Save the file and answer `{"type": "result", "requestId": "…", "output": {"path": "in/photo.jpg"}}`, within two minutes.
- `chat.typing`, every few seconds while an answer is being written.

Connect a bot with `kaji bots connector add <bot> plugin --plugin <plugin ID>`. `kaji bots connector list <bot>` shows the chats that wrote and are not allowed yet.

## Workflows on hooks

A saved workflow with `trigger: hook:<event>` runs when Kaji dispatches that event: `worktree.created`, `session.finished`, `session.error`, or a provider hook event forwarded by `kaji hooks <provider> <event>`. Event fields are available as `${{ event.<field> }}`.

## The plugin directory

`kaji plugin find [text]` lists the plugins that Kaji's repository names, the same as Settings > Plugins > Find plugins, and `kaji plugin install <id>` installs one of them.

To list a plugin there, open a pull request against `yldm-ai/kaji` that adds an entry to `packages/daemon/plugins/directory.yaml`; the comment at its top names the fields. The repository of the plugin must be public, and `ref` is the full commit that is to be reviewed and installed. A new release needs a pull request with its commit; whoever has the plugin is then offered the update.

## Developing

1. Create the directory and manifest.
2. `kaji plugin add ./my-plugin`.
3. Run the slash command or trigger the hook, and check the script's output.
4. After editing the manifest, run `kaji plugin add` again to re-register it.

Keep scripts idempotent: hooks can run more than once for the same worktree.
