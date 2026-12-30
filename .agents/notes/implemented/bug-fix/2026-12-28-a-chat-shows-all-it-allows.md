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

- What is not understood completely is left to Kaji. `SessionPermissionRequest.Whole` is set only by a provider that knows this kind of request in full, and a chat decides nothing without it. `packages/daemon/agents/providers/whole_call.go` lists the calls with every field that they can have: the command, edit, write, read, fetch and search of Claude Code, the command of Kaji's own agent and of Codex, and the shell of an ACP agent. A command of Muse counts when its words have no spaces. The agent must also be able to allow it once. A new tool, a new field, the tools of servers and of Kaji itself, changes of files by Codex and ACP agents, and leaving plan mode wait in Kaji.
- The same holds for letters. A chat shows ASCII, Latin, Chinese, Japanese and Korean letters, common punctuation and pictures. A permission with a Cyrillic or Greek letter waits in Kaji, because many look like Latin ones; a question may have them in words of their own. More than three line breaks or 40 spaces in a row, and what Feishu would format in a plain message, are left to Kaji too.
- Only the command itself is not shown twice, and only the description of a command is left out. The name of the tool is short and plain, and stands in code marks where the service shows Markdown.
- Questions are checked as a whole before the first one is shown, stand in a block of code, and each passes the masking of secrets.
- The chat decides only for a turn that began with a message from the chat. For any other turn, and for one that went on after a restart, it says that this waits in Kaji.
- An answer takes the request before it is delivered, so the second one hears that nothing waits. A request with an ID that still waits gets its own, and an answer from a chat counts only while the request is still the one that was shown.
- In Telegram an answer counts only when the person wrote it. Feishu and DingTalk do not tell a forwarded message from a written one.

## Alternatives considered

- A list of what is dangerous: the review found new cases as long as it went on, and the next agent brings others.
- Showing the change of Codex in the chat: the text comes with another event and may be longer than a message. Kaji shows it.

## Consequences

- Many more requests than before are decided in Kaji. Whoever wants another call in chats adds it to `whole_call.go` after looking at what each field does.
- The flag stays in the daemon (`json:"-"`), so clients neither see nor set it.

## Verification

- The tests in `packages/daemon/automation/bots/chat_approvals_test.go` and `packages/daemon/agents/session/one_answer_test.go` fail with the code before. `whole_call_test.go`, `acp_permission_test.go`, `codex_events_test.go` and `muse_test.go` in `packages/daemon/agents/providers` say which requests a chat may decide.
- No account of a chat service was used.
