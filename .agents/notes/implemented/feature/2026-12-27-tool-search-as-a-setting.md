# Agent Note: Tool search as a setting

Status: implemented

## Problem

A session could start with the orchestration tools only and load the other groups through `tool_search`, but only when somebody wrote `kaji_tools.mode: deferred` for its provider into `config.yaml`. Everybody else paid for the descriptions of all tools with every session.

## Decision

- **One switch for the computer: Settings > Session tools > Find tools when needed**, `kaji_tool_search` in `config.yaml` and for `kaji daemon config set`.
- **It is off at first.** Not every agent reads a changed tool list, and a search costs one more step.
- **A mode that a provider's own policy names wins**, `all` as well as `deferred`. A policy that names none follows the switch.
- **An older app that saves the settings does not turn it off**, and the switch is disabled for a daemon that does not know it.

## Alternatives considered

- **A switch for each provider in the app**: eight switches for a thing most people decide once. The policy in the file stays for that.
- **On for everybody**: Claude Code has a tool search of its own, and the agents that ignore a changed list would have to go through `tool_call` for each terminal.

## Consequences

- External MCP clients still get the whole catalog.
- A running session keeps its list until its agent connects again.

## Verification required

`TestToolSearchOfTheHost`, `TestConfigFromAnOlderClientKeepsTheCaps` and the app scenario `TestKajiAcceptSettings`.
