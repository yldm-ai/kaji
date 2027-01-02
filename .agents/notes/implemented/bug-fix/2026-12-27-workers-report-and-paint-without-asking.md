# Agent Note: Sessions report and paint without asking the user

Status: implemented

## Problem

In the default mode Claude Code asks before every tool of an MCP server. Each `canvas_draw` of a painter and each `report_progress` therefore waited for a click, although the instructions of Kaji's own server tell every session to report. A swarm of painters stood still at its first strokes, and workers that had finished did not end. The demo provider asks for nothing, so no test showed it.

## Decision

- **Three tools of the daemon's own server need no answer from the user in any mode**: `report_progress`, `canvas_look` and `canvas_draw`. They show something in Kaji and reach no file, no command and no other session.
- **The list is short and written out** (`toolsWithoutQuestion` in `session/own_tools.go`). A tool belongs on it only when the worst call of it is a wrong picture or a wrong sentence about the session itself.
- **The name alone is not enough.** A user's own server may be called `kaji` and replaces the daemon's. The tools count as the daemon's only when the session's server of that name has the daemon's address.
- **Antigravity's calls get the same name** (`mcp__<server>__<tool>`, `antigravityMCPRequest` in `providers/acp_transformers.go`). It titles them "MCP Tool report_progress", so its sessions stopped at their first report. The server and the tool are in the input, which the model writes, so they are read only from the tool `call_mcp_tool` and only for a server that the turn configured.
- **Codex's questions get the same name** (`codexElicitationTool` in `providers/codex.go`). Codex names the tool only in the text of its question, so it is read from there, for a question that Codex marks as the approval of a tool and only for the server `kaji`. With another wording the question stays a general one and waits for the user.
- **Plugins are asked first**, so that one can still refuse.

## Alternatives considered

- **Allow all tools of Kaji's server**, as side chats that only read do: there the server refuses what changes something. Here it does not, and `create_session` or `run_prompt` would let a session do through another one what it must ask for itself.
- **Have the provider accept whatever Codex asks for Kaji's own server**: built in #2523 and never in effect, because the worker process did not get the field. Tried with the field passed on, a supervised Codex session opened a terminal and ran a command in it without a question.
- **Pass the tools to Claude Code as allowed**: saves the round trip. It would be one way for each agent, and plugins would no longer hear of the calls.
- **Start workers in the auto mode**: a worker would have more rights than its lead, which the user did not give.
- **Mark the tools as read-only in their MCP annotations**: agents are free to ignore the hint, and it is not true for `canvas_draw`.

## Consequences

- What a session reports can leave the computer through the webhook of the control center, as before; known secrets are taken out first. Whoever sets up a webhook decides that, not the answer to a question about one call.
- Workers in the default mode still ask before they change something or commit. Since [low-risk requests do not wait](../feature/2026-12-27-low-risk-requests-do-not-wait.md) they do not ask before they read.

## Verification

`TestReportsAndPaintingAskNobody` in `session` covers both modes, tools that are not on the list, and a server of the user with the same name. `TestACPPermissionRequestNamesTheShell` covers Antigravity's calls, with a command that claims to be one.
