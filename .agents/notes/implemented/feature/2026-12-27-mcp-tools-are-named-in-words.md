# Agent Note: The tools of MCP servers are named in words

Status: implemented

## Problem

Agents call the tool of an MCP server `mcp__server__tool`, and Kaji showed that name as it is: in chats, in approvals, in notifications and as the name of a picture.

## Decision

- `protocol.ToolLabel` turns such a name into the tool in words and its server: "Take screenshot · browser". The server keeps the name the user gave it, because that is how it stands in the settings.
- It is applied only where a name is shown. The timeline, permission rules, plugins, the command line and what models read keep the name itself, so a rule still matches and a script still finds it.
- Every other name stays as it is, also one with `mcp__` further inside, such as the free titles of ACP agents.

## Alternatives considered

- Changing the name in the daemon when a tool starts: rules, the auto reviewer and older conversations use the raw name.

## Consequences

- A name in another form, such as the server and the tool joined by one underscore, is shown as the agent sends it: it cannot be told from the name of a built-in tool.
- `kaji` and a conversation saved as a file keep the name itself, in the file as code.

## Verification

- `packages/protocol/tool_label_test.go` checks the names, `TestLatestStepStaysBetweenCalls`, `TestWithNotificationActionShowsTheFullOperation` and `TestAskedNeeds` the texts, `TestKajiToolPictures` the chat on the desktop and on the phone.
