# Agent Note: A closing daemon ends the streams of its agents

Status: implemented

## Problem

A daemon that is replaced keeps its address, and clients [wait for the next one](../architecture/2026-12-27-one-daemon-process.md), normally for less than a second. They waited for about four as soon as one agent was there, also an idle one. An MCP client keeps a GET request open for as long as it runs, for events from the server. `http.Server.Shutdown` waits for every open request, so each close used up its whole limit of three seconds.

## Decision

- **The event streams of the MCP endpoints end when the HTTP server begins to shut down** (`streamsUntil` in `packages/daemon/server/session_mcp.go`): those of Kaji's tools, of plugins and of the servers that somebody signed in to. The address is closed to the old daemon by then, so a client that connects again reaches the next one.
- **Only GET requests end.** A call of a tool is a POST and still has the three seconds (`shutdownWait`) for its answer.

## Alternatives considered

- **A shorter limit for the shutdown**: one line, but it cuts calls of tools that are about to answer.
- **End the streams at the start of `Close`**: the daemon still takes connections then, so an agent would open its stream again at the old one.
- **`http.Server.Close` instead of `Shutdown`**: it cuts calls of tools too.

## Consequences

- The daemon that closes is the one that needs this, so the first update to a build with it still takes the three seconds.
- A tool call that runs for longer than three seconds still uses up the limit.

## Verification

`TestCloseDoesNotWaitForStreamsOfAgents` closes a daemon with an open stream, and `TestStreamsUntilLeavesCallsAlone` keeps a POST. `TestSessionMCPGoesOnAfterARestart` has the client come back.
