# Agent Note: A session tells which MCP servers it goes without

Status: implemented

## Problem

A shared MCP server that named a secret nobody had set, whose sign-in the service had taken back, or that did not start gave the agent no tools. The daemon wrote a line in its log and the session said nothing: the agent just answered without the tools. In Settings the fault showed only after a press on Test, which looked like any other server until then. Deleting a server there took one press and its sign-in with it, and the JSON every server's page offers had to be taken apart by hand, although `kaji mcp import` reads it.

## Decision

- **The session says it, as a warning in the turn.** What the daemon knows before the turn starts, a missing secret or an ended sign-in, holds for every agent. A server behind a sign-in is reached through the daemon, which reports what goes wrong on the way. Claude Code and Codex name the servers that failed to start; they are told apart from the servers the user gave the agent itself, which stay the agent's matter.
- **Once for as long as it lasts.** A server named in the turn before is not named again; one that worked in between is.
- **An ended sign-in leaves a mark.** The grant is replaced by one without a token, so that "ended" differs from "never signed in" and from "signed out". A new sign-in replaces it, a sign-out removes it, another address makes it void.
- **The list carries what the daemon knows without reaching a server** (`problem`, `signInOver`), so Settings and `kaji mcp ls` show it at once. Reaching a server stays with Test.
- **Deleting asks in the row**, and pasting an `mcpServers` object fills the form, or saves its servers together when it has several. The CLI and the app read it with the same function.

## Alternatives considered

- **Test each server when a session starts or Settings opens**: it would start every command and package runner once more, only to find what the agent finds anyway.
- **Leave a broken server out**: then the agent could not say either why a tool it was asked for is missing.
- **A notice in every turn**: true, but a server somebody left behind would fill the conversation.

## Consequences

- Other agents than Claude Code and Codex do not say that a server failed to start, only the daemon's part is told for them.
- Clients that may not manage servers see that a sign-in ended, not which secret is missing.

## Verification

`TestSessionHearsOfAnMcpServerWithoutItsSecret` runs four turns with, without and again with the fault; `TestSignInToMcpServer` covers the ended sign-in; `TestAgentsTellWhichMcpServersFailed` the messages of both agents, of which Codex's follows the schema of its installed app-server and Claude Code's its documentation; `TestParseMcpServers` the pasted object; `TestKajiSharedMcpServers` the app.
