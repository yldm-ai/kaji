# Agent Note: Waiting sessions get the answers that the policies promise

Status: implemented

## Problem

[Low-risk requests do not wait](../feature/2026-12-27-low-risk-requests-do-not-wait.md) and [routine asks are answered](../feature/2026-12-27-routine-asks-are-answered-by-policy.md), yet sessions stood in `needs_input` for hours. Several gaps had the same effect:

- **Common reads were not on the list**: `git -C <dir> status` and `ps aux`, for any agent.
- **A read of Antigravity was not known as one.** An ACP agent sends a title such as "File a.go" and says "read" and the path beside it. The folder of its commands, `Cwd`, was not read either, so they were judged in the folder of the session, and tests of another project passed.
- **An update of the daemon took Kaji's tools from sessions that outlived it.** An MCP session was in the memory of the old daemon. The protocol has a client start a new one after a 404. agy does not, and every later call failed with "session not found", those that report progress too.
- **The digest said how many sessions wait, not for what.** The needs were in its data. Its text and the table of `kaji control digest` left them out.
- **Plain wordings were not routine**, such as "Should I run the tests and continue?" or "Want me to push so Muse can open the PR?". "Ready for your go-ahead to push." did not even count as a question, so the session was `done`.

## Decision

- **`git -C <dir>` counts as `cd <dir>` for that one command**, only in the low-risk policy. `ps` passes with a list of options that leaves out those showing the environment.
- **An ACP request to read one file is named `Read` and has its path** (`acpReadPath`), and is then judged like the reads of other agents: files elsewhere pass and credentials wait. The path comes from the locations of the call, or for Antigravity from its input. A request without a file, with several, with a change in it, or for a tool of an MCP server keeps its title and waits.
- **`Path` and `Cwd` of the input count like `path` and `cwd`** (`toolaction.FromRequest`). A folder that is relative is one below the session's.
- **The daemon goes on with an MCP session it does not know, under the same ID** (`resumeMCPSession`), when the caller proved to be one of its sessions. It starts the session as the client had. All deferred tool groups are loaded in it, because which ones were is not known.
- **The text of the digest names each waiting session, its host, its age and what it waits for**, the longest wait first. It may be 16,000 characters long instead of 1,000, which is room for dozens. The table has the column `WAITS FOR`.
- **The list of routine words knows tests, the implementation and starting the next part.** Handing the pull request to somebody else by name is taken out before the words are judged, but only for opening or reviewing it.

## Alternatives considered

- **Answer MCP calls of unknown sessions without a session** (the stateless mode of the SDK): less code. The stream that a client keeps open would still be refused, and Go clients end the whole session then.
- **Keep MCP sessions in the database**: they would have to be written for each client and each daemon start, and hold nothing but the ID and the loaded groups.
- **Repeat `session.stuck` until somebody answers**: rejected in [the control center reports transitions](../feature/2026-12-26-control-center-reports-what-matters.md); the digest repeats every wait, now with its question.

## Consequences

- "Always allow" for a read of an ACP agent now covers its other reads in the session, as it does for other agents. It covered one title before.
- An MCP session that agy has already given up stays lost until the agent starts anew. Only later restarts are covered.
- A client that would have started a new MCP session after a restart now goes on with the old one, and does not hear that the tools changed with the update.
- The text of the digest has commands and questions, shortened and with secrets masked. The pages, which can be open to a network, still leave requests out.

## Verification

`TestLowRisk`, `TestRoutineAsk` and `TestTrailingAsk` have the new cases with the ways around them. `TestACPPermissionRequestNamesTheReadFile` has what is a read and what is not, and `TestLowRiskReadsTheInputOfAntigravity` how reads and commands are judged. `TestSessionMCPGoesOnAfterARestart` keeps a client over a restart, and refuses an outside client and a wrong token. `TestPermissionRequestSurvivesARestart` compares the time of the request before and after. `TestDigestSummarySaysWhatEachSessionWaitsFor` has 41 waiting sessions.
