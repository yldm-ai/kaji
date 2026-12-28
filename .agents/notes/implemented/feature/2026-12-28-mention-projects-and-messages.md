# Agent Note: Projects and single messages can be mentioned

Status: implemented

## Problem

"@" in the composer offered files, subagents and whole conversations. A user who meant another project had to write out its path, and one who meant a single message had to select its text, which works only in answers and only in the conversation on screen.

## Decision

- **Projects.** "@" lists the other projects of the computer by name. Choosing one attaches where its main checkout is, its default branch and its open workspaces with their paths and branches. The address of the remote is left out, as it can hold a password.
- **Messages of this conversation.** From two letters on, "@" lists up to four messages that contain them, the newest first, the user's own as well as answers. An answer becomes the quote that selecting its text makes.
- **Messages of other conversations.** The conversation search has a button at each message it found that adds it to the composer on screen. The dialog stays open, so several can be added. The session gets the excerpt, the title and time, and how to read the rest with `get_session_activity`. A message of another computer comes with its excerpt alone, as its session is not there to be read.
- **They are attached, not written.** The chip can be removed, and the draft holds no identifiers.
- Projects, the user's own messages and found messages are `pr_context` attachments, whose text every daemon passes on, so the change needs no new daemon.

## Alternatives considered

- **Search all conversations in the "@" list**: a list asks for its rows once for each query, so what a daemon answers later would show only with the next letter.
- **Mentions of computers and schedules**: a computer is reached through its sessions, which "@" lists already, and a schedule has no content for a session to read.
- **Several at once in the "@" list**: the list closes with the row that is chosen, and the framework has no way to keep it open.

## Consequences

- Only the part of the conversation that is loaded is searched by "@". The conversation search has the rest.
- The excerpt of a found message is what the search returns, not the whole message.

## Verification

`mentions_test.go` covers what is offered and attached, `composer_completions_test.go` the order of the rows, and `TestKajiCompletionTriggers` the lists and chips in the app.
