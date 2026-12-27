# Agent Note: A conversation as a picture

Status: implemented

## Problem

A conversation left Kaji only as Markdown or JSON. Somebody who wants to show an answer in a chat, a slide or a post took a screenshot, which ends at the window's edge and has the sidebar in it.

## Decision

- "Picture…" is a fourth choice where a conversation is saved. It opens a dialog with the messages on the left and the picture on the right. The last question and its answer are chosen at first. Every message of the conversation can be chosen, also those of turns that the chat has not loaded.
- The picture is an HTML page in a web view, rendered as a whole with `Ref.Snapshot` and `FullPage`, so it can be longer than the screen and what the dialog shows is what is saved. It has the colors of the app.
- Access keys that show by their shape are left out, as in the other files.
- The page loads nothing and runs no script. A picture that an answer links to would tell its server who looks at it, and when.
- Copy puts the picture on the clipboard, Save asks for a place.

## Alternatives considered

- Capture the chat itself: `Scope.Capture` takes only the part that is on the screen, so a long answer had to be scrolled and joined, with tools, buttons and hidden rows in between.
- Draw the text with `Scope.RenderDrawing`: Markdown, tables and code would need a layout of their own.
- One link to a page on a server: it would publish the conversation.

## Consequences

- `github.com/yuin/goldmark`, which the daemon already uses, becomes a direct dependency of `apps/kaji`.
- Only macOS, Windows and Linux have it. Android cannot render a page beyond its view, and phones show no such dialog.
- Attached pictures, tool calls and diffs are not in the picture. Code has no colors.

## Verification

- `go test ./internal/chatpicture` checks what the page contains and that it has no script and loads nothing.
- `TestKajiConversationPicture` chooses messages, all and none, saves and copies.
