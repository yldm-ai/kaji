# Agent Note: How long a quiet agent stays

Status: implemented

## Problem

Kaji keeps the process of Claude Code between two messages, so that the next one starts at once and background work goes on. A process without work was released after ten minutes, for everybody. That is long on a small server with many sessions, and short for somebody who answers after a meeting: a new process reads the whole conversation again.

## Decision

- **`agent_idle_minutes`, 10 at first, up to a day; 0 keeps the process.** The app offers it in Settings > Daemon, the command line with `kaji daemon config set agent_idle_minutes 60`.
- **A turn takes the value along when it starts.** The process may run in a worker that outlives the daemon, and such a worker has no access to the settings.
- **Work still counts first.** A process with a turn, a background task or a running subagent is never released, whatever the setting says.
- **An older app that saves the settings leaves the value alone**, and the row is disabled for a daemon that does not know it.

## Alternatives considered

- **A time for each session or agent**: only Claude Code keeps a process that long; the others start one for each turn or share a server.
- **Releasing the longest quiet process when memory runs short**: the warnings about the computer's resources already name the heaviest sessions, and the user decides.

## Consequences

- A changed value counts from the next message of each session.

## Verification required

`TestAgentIdleMinutesSetting`, `TestClaudeSessionIdleRelease`, `TestConfigFromAnOlderClientKeepsTheCaps` and the app scenario `TestKajiKeepSessionsAliveVisualAcceptance`.
