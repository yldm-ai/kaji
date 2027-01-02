# Agent Note: Bots whose agent takes no tools use the command line

Status: implemented

## Problem

The primary bot follows the agent that the host starts with, which can be Pi. Pi takes no MCP servers, so its sessions get none of Kaji's tools, while the prompt of a bot names more than ten of them as the way to work. Asked to deal with nine blocked sessions, such a bot called nothing at all and told the owner to "enable `bot_list_items`", which nobody can do for it. It had full access to a shell in which `kaji` would have answered.

## Decision

- `Service.systemPrompt` adds a section to the prompt of a bot whose agent reports no `SupportsMcpServers`. It says that the tools are missing for good and names the `kaji` command for each of the jobs: sessions and what they wait for, the bot's items, a question to the owner, a worker, other bots and groups.
- Only work of the owner gets the section. A session for somebody outside keeps the prompt without it.
- An agent that the host does not know at this moment counts as one that takes tools, so a reload does not change a prompt.

## Alternatives considered

- To give the primary bot only an agent that takes tools. The bot then no longer runs on the agent the user chose in the guide, which [is the rule](2026-12-29-the-primary-bot-starts-with-an-agent-of-the-host.md), and a bot that somebody put on Pi by hand would stay as it was.
- To bring Kaji's tools into Pi through an extension of Pi. It would need a bridge to MCP in Pi's own language that follows Pi's versions, for what the command line already does.

## Consequences

- The command line has no limits for each bot as the tools have: a bot in full access already had that shell. Modes of Pi without a shell gain nothing from the section.
- A new tool that the prompt of bots relies on needs its command in this section too.

## Verification

- `packages/daemon/automation/bots/prompt_test.go`: who gets the section.
- `TestPiTakesNoToolsOfKaji` in `packages/daemon/server/start_agent_test.go`: the agents the daemon counts.
