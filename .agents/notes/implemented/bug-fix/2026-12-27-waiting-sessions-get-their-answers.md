# Agent Note: Waiting sessions get the answers that the policies promise

Status: implemented

## Problem

[Low-risk requests do not wait](../feature/2026-12-27-low-risk-requests-do-not-wait.md) and [routine asks are answered](../feature/2026-12-27-routine-asks-are-answered-by-policy.md), yet sessions stood in `needs_input` for hours. An Antigravity session on one host made five tool calls in three hours, all of them reads. Several gaps had the same effect:

- **The policy did not recognise the requests.** ACP describes a request only by a title. That of agy is a sentence ("MCP Tool list_workspaces") or the whole command, and Kaji took it for the name of the tool. No list knew such a tool. "Allow always" was kept for that one title, so the next command asked again, however often somebody approved.
- **Common reads were not on the list**: `git -C <dir> status` and `ps aux`, for any agent.
- **An update of the daemon took Kaji's tools from sessions that outlived it.** An MCP session was in the memory of the old daemon. The protocol has a client start a new one after a 404. agy does not, and every later call failed with "session not found", those that report progress too.
- **An update made each wait look new.** The worker asks its request again, and the daemon gave it the current time. With several updates an hour, the age never told how long a session had really waited, and `session.stuck` came late and again.
- **The digest said how many sessions wait, not for what.** The needs were in its data. Its text and the table of `kaji control digest` left them out.
- **Plain wordings were not routine**, such as "Should I run the tests and continue?" or "Want me to push so Muse can open the PR?". "Ready for your go-ahead to push." did not even count as a question, so the session was `done`.

## Decision

- **An ACP vendor says what its requests are about** (`acpVendor.permission`). For agy, `ServerName` and `ToolName` become `mcp__<server>__<tool>`, `CommandLine` a command with its folder, and a read its file. A request with only a part of these stays as it was. The policies, the rules of "allow always" and the events then work as for other agents.
- **`git -C <dir>` counts as `cd <dir>` for that one command**, only in the low-risk policy. `ps` passes with a list of options that leaves out those showing the environment.
- **The daemon goes on with an MCP session it does not know, under the same ID** (`resumeMCPSession`), when the caller proved to be one of its sessions. It starts the session as the client had. All deferred tool groups are loaded in it, because which ones were is not known.
- **A closing daemon leaves open requests in the record of the session.** The next one takes the times from there by the ID of the request, which the worker keeps, and clears the record as before.
- **The text of the digest names each waiting session, its host, its age and what it waits for**, the longest wait first. It may be 16,000 characters long instead of 1,000, which is room for dozens. The table has the column `WAITS FOR`.
- **The list of routine words knows tests, the implementation and starting the next part.** Handing the pull request to somebody else by name is taken out before the words are judged, but only for opening or reviewing it.

## Alternatives considered

- **Guess from the title in the general ACP code**: would cover every agent at once. A title is text of the agent, and an MCP tool with an argument named like a command would pass as a local command.
- **Answer MCP calls of unknown sessions without a session** (the stateless mode of the SDK): less code. The stream that a client keeps open would still be refused, and Go clients end the whole session then.
- **Keep MCP sessions in the database**: they would have to be written for each client and each daemon start, and hold nothing but the ID and the loaded groups.
- **The worker notes when it asked**: would also work after a crash. Workers of the old build go on for days and do not do it.
- **Repeat `session.stuck` until somebody answers**: rejected in [the control center reports transitions](../feature/2026-12-26-control-center-reports-what-matters.md); the digest repeats every wait, now with its question.

## Consequences

- An MCP session that agy has already given up stays lost until the agent starts anew. Only later restarts are covered.
- A client that would have started a new MCP session after a restart now goes on with the old one, and does not hear that the tools changed with the update.
- After a crash the ages start anew when the record was not saved, as before.
- "Allow always" for a command of agy now allows all of its commands in that session, as it does for Claude Code. The choice for only this command is offered beside it.
- Other ACP agents whose titles are sentences keep the old behavior until their vendor has a `permission`.
- The text of the digest has commands and questions, shortened and with secrets masked. The pages, which can be open to a network, still leave requests out.

## Verification

`TestAntigravityPermission` has what agy sends. `TestLowRisk`, `TestRoutineAsk` and `TestTrailingAsk` have the new cases with the ways around them. `TestSessionMCPGoesOnAfterARestart` keeps a client over a restart, and refuses an outside client and a wrong token. `TestPermissionRequestSurvivesARestart` compares the times. `TestDigestSummarySaysWhatEachSessionWaitsFor` has 41 waiting sessions.
