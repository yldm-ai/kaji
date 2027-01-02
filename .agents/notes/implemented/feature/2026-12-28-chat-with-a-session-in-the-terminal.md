# Agent Note: Chat with a session in the terminal

Status: implemented

## Problem

On a machine that is only reached over SSH there was no way to work with a session in one place. `kaji attach` printed what the session did and took no input. Sending a message, allowing a tool, answering a question and stopping were four other commands, each with the ID of the session.

## Decision

- **`kaji attach` is the chat** when input and output are a terminal. With `--plain`, with `--json` or YAML, in a pipe and with `TERM=dumb` it prints as before, so scripts keep working.
- **Finished rows go into the terminal's own scrollback**, and only what still changes is drawn below: the text being written, running tools, waiting messages, the open question, the message box and one status line. Scrolling, searching and selecting are those of the terminal, tmux or screen, and the conversation stays after leaving.
- **What the session waits for opens above the message box**: a permission with "once", "in this session" and "deny", a plan, or a form one question after the other. Arrows or a number choose, and text answers a question or says what to change in a plan. The keys belong to the message box as soon as something is typed, and a question takes no key in its first half second, so nothing is allowed by a key meant for something else.
- **Esc twice stops, Ctrl+C leaves.** Stopping also ends the subagents, so one press only asks. Leaving never stops the session.
- **Text of a session can't drive the terminal**: escape sequences and control characters in messages, commands and tool output are taken out before they are shown. Markdown can also write them as character references such as `&#27;`, which are plain text until Glamour renders them, so Glamour must stay at v2.2.0 or later, which takes them out then ([GHSA-7r69-2j7x-frmh](https://github.com/charmbracelet/glamour/security/advisories/GHSA-7r69-2j7x-frmh)). A command to be allowed that is too long to show says how many lines are missing.
- **The terminal's own cursor stands in the message box**, so an input method opens its list there, and colors are the terminal's 16.
- **Libraries**: Bubble Tea, Bubbles, Lip Gloss and Glamour (all MIT) draw the chat, edit the text and render Markdown.

## Alternatives considered

- **A full-screen view with panes**, as alma has: it needs its own scrolling, search and copying, which are worse than those of the terminal, and nothing is left after leaving.
- **A new command**: `attach` is the word people know from tmux and Docker, and following without being able to answer is rarely what one wants.

## Consequences

- `kaji attach` in a terminal now takes the keyboard. Who only wants to watch uses `--plain` or `kaji logs --follow`.
- The chat starts with the last 60 rows; `kaji logs` has all.
- Starting a session, choosing its model and attaching files stay with `kaji run` and `kaji send`.
- When the connection ends the chat comes back by itself, see [the note on that](2026-12-28-the-terminal-chat-comes-back.md); with `--plain` the command ends with the error.

## Verification

`chat_test.go` drives the chat without a terminal: rows once and in order, text cut by the host, sending, the two presses, permissions, forms, plans, secrets, escape sequences and the size of the view. `chat_view_test.go` renders such references in every place of a Markdown text and looks at what the program writes to its terminal. It was also used in a real terminal on Linux with the demo agent.
