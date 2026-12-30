# Agent Note: Bots read and send files in chats

Status: implemented

## Problem

A bot in Telegram, Discord, Feishu, Lark or DingTalk answered every photo, file and voice message with "Only text can be read here", and the text of a photo reached it without the photo. A chart or a report it made could not leave the computer.

## Decision

- `chatapp.Message` has `Files`. Nothing is fetched before the daemon knows that the person may ask and that the limit a minute is not used up. A file has at most 20 MB, which is what Telegram gives a bot, and a message at most ten.
- Files are saved in `inbox/` of the bot, under a name that Kaji makes from the sender's, and go to the session as attachments, so each agent gets pictures the way it gets those of the app. Files older than 30 days are removed when another one comes. The type is taken from what the file holds.
- Telegram sends the photos of an album as one message each. Those that follow within a second are joined, since a turn per photo would answer several times.
- A voice message becomes text with the engine that is set for dictation, on a server the user named or with whisper.cpp. An API key that the environment has for other work is not enough: what other people say goes to no service that nobody chose for it. Without an engine the bot asks the person to write. DingTalk sends the words along.
- Messengers record Ogg Opus, which whisper.cpp does not read, so it is decoded to WAV first, with at most 15 minutes.
- A bot sends a file by saving it in `outbox/` and linking it in its answer. Only this folder is read, through `os.Root`, so neither `..` nor a symlink leads out of it. A text that holds a saved secret stays, because the same secret in words would be masked. The person reads what could not be sent.
- A session that answers in a chat is told that its answer is read there, where files come from, and to send only what was asked for.
- It is also told that a visual or a made picture is shown only in Kaji. For somebody in the chat it saves the visual as an HTML file with its own colors, or as a picture, and links that. Kaji does not send visuals by itself: a page needs the colors of Kaji, and a chat shows no HTML.

## Alternatives considered

- A tool that sends a file: a session with the untrusted words of a stranger would get a tool that acts by itself, at any time and as often as it likes. The link belongs to the one answer that goes out anyway.
- Any file the answer links: an answer that quotes a path would then send that file.
- `ffmpeg` for the voice messages: most computers do not have it.
- Sending voice messages: a spoken answer needs an encoder and a voice, and nobody asked for it.

## Consequences

- New dependency: `github.com/pion/opus` v0.2.0 (MIT), a decoder in pure Go.
- A Feishu or Lark app needs the permissions `im:message:readonly` and `im:resource` for files. The invitation link of a Discord bot asks for the permission to attach files; on a server it is on already, the permission has to be given there.
- DingTalk takes a file only as a message of the robot, not under the address for answers.
- A photo that comes more than a second after the others of its album starts a turn of its own.

## Verification

- `packages/daemon/automation/bots/chats_files_test.go` runs real sessions against local servers of the four services: albums, file names that try to leave the folder, a file that is too large, a voice message with and without speech to text, links out of the outbox, a symlink, a saved secret, and files that cannot be read. No account of any service was used.
- `TestTranscribeMessage` decodes a recorded message, and proves that an API key alone sends nothing.
