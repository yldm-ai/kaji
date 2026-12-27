# Agent Note: A Chat Shows All That It Allows

Status: implemented

## Problem

A permitted person can approve in a chat what a session asks for (see `../feature/2026-12-28-approve-in-chats.md`). A review looked for ways to get an approval for something other than what the person read, and found these:

- Letters that show nothing passed the check, because Go counts a Hangul filler, a variation selector and an empty Braille cell as printable. So did a Cyrillic letter inside a Latin address, and hundreds of empty lines in front of the second half of a command.
- The name of the tool stood outside the block of code without any check. Some agents write free text there, which could end the message and begin another one.
- A field with the same value as the command, and every field called description, was left out, also for the tool of a server where both decide what happens.
- Some requests do not hold what they allow: a change of Codex names only the files, a few agents show a change beside the input of the call, and Muse gives the words of a command joined with spaces.
- With some agents "allow once" falls back to a grant for the session when they offer nothing narrower. Leaving plan mode, and Kaji's own tools, which can set another mode, came as ordinary requests.
- The text of a question was shown with its formatting, a line break inside a choice could pass for another choice, and from the second question on secrets were not masked.
- When the owner worked in the session of a chat and somebody wrote to it meanwhile, the chat was shown the request of the owner's own turn, and could decide it.
- Two answers at the same moment, one in Kaji and one in the chat, were both reported as taken, although only one was.
- An agent can use the ID of a request again. The answer then went to the later request.
- A message that somebody forwarded, or sent through another bot, counted as their own word, and the ID under which Telegram delivers the posts of a linked channel could be given the right.

## Decision

- What a chat cannot show exactly is left to Kaji: letters that hide, signs that pass for a slash or a semicolon, a word with letters of Latin and of an alphabet that has the same shapes, more than three line breaks or 40 spaces in a row, and what Feishu would format in a plain message. The colored form of a sign, as in a warning sign, is still shown. The name of the tool passes the same check, is one line, and stands in code marks where the service shows Markdown.
- Only the command itself is not shown twice. The description is left out only for tools that are not from a server.
- `SessionPermissionRequest.onlyInKaji` is new. A provider sets it when the request does not hold all that it allows, or when the agent can only allow more than this once. The chat then says that this waits in Kaji. Kaji's own tools are always left to Kaji.
- Questions are checked as a whole before the first one is shown, stand in a block of code, and each passes the masking of secrets.
- The chat decides only for a turn that began with a message from the chat. For any other turn, and for one that went on after a restart, it says that this waits in Kaji.
- An answer takes the request before it is delivered, so the second one hears that nothing waits. A request with an ID that still waits gets its own, and an answer from a chat counts only while the request is still the one that was shown.
- In Telegram an answer counts only when the person wrote it. Feishu and DingTalk do not tell a forwarded message from a written one.

## Alternatives considered

- A table of letters that look alike: whole words can be built from it too, but it is long, and a word that mixes alphabets is rare enough to be left to Kaji.
- Showing the change of Codex in the chat: the text comes with another event and may be longer than a message. Kaji shows it.

## Consequences

- More requests than before are decided in Kaji: every change of files by Codex, commands of Muse whose words have spaces, and requests of agents that show their change only beside the input.
- A path with a folder in Cyrillic or Greek below one in Latin letters is left to Kaji.

## Verification

- The tests in `packages/daemon/bots/chat_approvals_test.go`, `packages/daemon/session/one_answer_test.go`, `packages/daemon/providers/acp_permission_test.go` and `codex_events_test.go` fail with the code before.
- No account of a chat service was used.
