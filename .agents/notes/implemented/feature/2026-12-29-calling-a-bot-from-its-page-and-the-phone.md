# Agent Note: Calling a bot, from its page and on the phone

Status: implemented

## Problem

A [voice call](2026-12-27-voice-call-with-the-session-agent.md) could be started only in the header of an open session on the desktop. A bot is met on its own page, which had no way to call it, and a bot that was never written to has no session to call. The phone, where people make calls, had none at all.

## Decision

- **The engine of the call stays as it is.** Recognition, speech and talking over the agent are those of the first note. This adds who can be called and where a call shows.
- **`bot.call.request` opens a bot's home conversation without a message.** It takes the same way as a chat (`Service.chat` with `OpenOnly`), so a call goes on in the session a chat would go on in, and starts a new one when the bot has none or its model or permissions changed. A paused bot refuses. The daemon announces it as the feature `BotCall`, without which the app shows no call button on a bot.
- **The words of a call go to the session, not through `bot.chat.request`.** They have to join the running turn, while a chat waits for its end.
- **The parts of a call are shared** (`internal/ui/workspace/call.go`): name, status, face, words and keys. The desktop puts them into its floating panel, the phone into a page.
- **On the phone a call covers the app** (`pages.PhoneCall`). The arrow or going back makes it a bar under the header, and only the red key ends it. What the bot asks shows as a card in the call, with the same answers as in its conversation.
- **Pressing the face silences what is being said**, on both. It does not stop the turn, just as talking over the agent does not.
- **The iPhone app declares the background mode `audio`**, so that a call goes on while the phone is locked.

## Alternatives considered

- **Starting the conversation with the first words of the call.** No new message on the wire. The call follows the replies of a session and checks the sign-in before the microphone opens, so it needs the session first.
- **A greeting that the bot speaks first.** It feels like a call that is answered. It costs a turn of a coding agent and several seconds before the user can say what they want.
- **A page in the phone's navigation stack.** It would come with a way back. A call outlasts the pages under it, and opening another page from a notice would bury it.
- **CallKit.** The system would show the call on the lock screen. NSGo has no API for it, and the user calls the bot, never the other way round.

## Consequences

- What a chat adds to each message of the primary bot, the list of the other bots and its open work, is not in a call. The bot has tools that read both.
- A call with a bot whose settings change meanwhile goes on with the old ones until the next call.
- App Review may ask what the background mode is for: voice calls, which the user starts and ends.
- Calling an ordinary session on the phone has no button yet. The page would show it as it is.

## Verification

- `TestBotCallOpensTheHomeConversation` runs the message against a daemon: no row is written, a second call and a chat use the same session, and a paused bot refuses.
- `TestKajiBotCall` and `TestKajiPhoneBotCall` hold calls against a stand-in for EveryAPI, with the sound in the test's hands.
- `TestCallPageKeepsItsKeysInReach` holds the page upright, on its side, with a request and as a bar. The pages were also looked at in a window on a Mac.
- Neither the microphone and the speakers of an iPhone nor a call behind the lock screen were tried on a device.
