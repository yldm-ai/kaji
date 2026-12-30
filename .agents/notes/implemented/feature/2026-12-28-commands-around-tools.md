# Agent Note: Commands of the owner before and after a tool

Status: implemented

## Problem

A person who wants every changed file formatted, or a kind of command never run, had to repeat it to each agent in its own configuration, or write a plugin. Plugins can answer a permission question before a tool, and nothing of Kaji ran after one.

## Decision

- Settings > Hooks lists commands that run before or after a tool, each for every tool, for shell commands, for file changes or for tools by name (`mcp__github__*`), with a time limit and a switch. "Shell commands" and "File changes" mean the tools of every agent, whatever it calls them (`packages/daemon/agents/toolaction`).
- A command gets the call as JSON on its standard input, in the shape of Claude Code's hooks, so that scripts written for those work, and `KAJI_TOOL`, `KAJI_TOOL_KIND`, `KAJI_FILE` and `KAJI_FILES` for one-line commands. Before a tool, exit code 2 refuses it with the text on standard error as the reason. After a tool, exit code 2 gives that text to the agent. Any other failure is a warning in the conversation and changes nothing, so a broken script does not stop the work.
- **A call cannot get around a command before it.** What the variables hold comes from the agent. A command that cannot start, that does not end in its time, or whose variable cannot carry its value (too long, a NUL character, on Windows also a character that `cmd` acts on), refuses the tool; after a tool the variable is only left out, and the JSON has it in full. `KAJI_FILES` has one file on each line, on Windows with `;` between them. A command runs in the folder of the session when the one the agent names is not there. It does not get `BASH_ENV`, `ENV` and exported functions of bash.
- **An agent from before an update does not drop them.** An agent with background work keeps its old process when the daemon is updated, and one from before these commands would ignore them without a word. A worker says when it is taken up whether it knows them. Where it does not, a turn with a command before tools is refused until the background work has ended, and one with only commands after tools runs with a warning. A new version of the worker's protocol would do it too, but it would end the turns that run during the update.
- **They belong to the owner of the host.** They are kept in the host's `config.yaml` under `tool_hooks` and reached only through `tool_hooks.*`, which needs `access.manage`. Operators and viewers neither see nor change them, `set_daemon_config` neither shows nor replaces them, and no command of `kaji` and no tool of an agent sets them. Nothing is ever read from a project, so opening a repository cannot start a command. An agent that runs as the owner could write `config.yaml` like any other file of the owner; that is the same question of permission as every file outside its project.
- **Every tool, also with full access, where the agent allows it.** Claude Code calls back for them through its control protocol, also for its subagents. Codex runs hooks of its own, which start `kaji _tool-hook` with the session's list from a file in Kaji's home. Codex runs that outside its sandbox while the agent may be able to write to the file, so the trusted command line carries the SHA-256 of the list, and a list that is gone or changed refuses the tool. Kaji marks only its own hooks as trusted, by their hash, and never turns Codex's trust off as a whole, so hooks that a project brings stay as untrusted as before. `features.hooks=false` in a trusted project would end all hooks, so Codex starts with them turned on, and those of a user who turned them off are disabled one by one for the session. Kaji's own agent runs them itself.
- **Other agents** ask only for some of their tools, so a command before a tool runs when they ask, and one after a tool when they report it finished. The page says so. While there is a command before tools, "always allow" is remembered by Kaji and not passed on to such an agent, which would otherwise stop asking.
- A turn keeps the commands it started with. What a command after a tool started goes on when the turn ends, up to its time limit.

## Alternatives considered

- **Hooks in the project, as Claude Code has them**: a cloned repository could then run commands on the owner's computer.
- **Write into the configuration files of the agents**: they belong to the user, and every agent has another format.
- **Start Codex with `--dangerously-bypass-hook-trust`**: this would also run the hooks of any project.
- **Stop the tool when a command before it fails in any way**: a missing program would stop all work. A command that has to be strict ends with exit code 2.
- **A tool for agents to set them**: an agent could then lift what is there to hold it.

## Consequences

A turn with a command before tools does not start with an old Codex without hooks, or one that falls back to `codex exec`; with commands after tools only, it runs without them and the conversation says so. A command runs for each tool call, so a slow one slows the agent down.

## Verification required

`TestOnlyTheOwnerSetsCommandsAroundTools`, `TestKajiAgentRunsCommandsAroundItsTools`, `TestClaudeRunsCommandsAroundItsTools`, `TestCodexTrustsOnlyTheCommandsOfTheOwner`, `TestCommandsRunBeforeToolsOfAnyAgent`, `TestCommandsRunAfterToolsOfAnyAgent`, `TestOwnerChangesHooks`, and the tests of `packages/daemon/agents/toolhooks`. Claude Code and Codex have to be tried with the installed programs when their hooks change: 2.1.358 and 0.180.0 did as described, on new and on resumed conversations.
