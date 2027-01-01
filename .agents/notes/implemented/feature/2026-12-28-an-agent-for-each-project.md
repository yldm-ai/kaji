# Agent Note: An agent for each project

Status: implemented

## Problem

A new session started with the agent and model used last on the computer, whatever project that was for. Someone who works on one project with Codex and on another with Claude changed the agent at every switch, or started a session with the wrong one.

## Decision

A project can have an agent of its own, with or without a model, in `Project.agent` on its host. The project's page has one row for it, "Agent for new sessions", which lists each agent and its models and starts with "Same as last time". `kaji project update <id> --agent claude/opus` sets it on the command line.

- New sessions of the project start with it where the user picks nothing: on Home, in the "New workspace" dialog, in a new session's draft, in a workspace that has no session yet, for cards of a board that names no agent, and with `kaji run` in the project's folder or workspace without `--provider`.
- `kaji run` and `kaji schedule create` without `--provider` take the project's agent, else the host's default, by the rule that a workflow step without a provider follows. There is one function for it, `protocol.AgentForDir`, which the daemon calls with its store and the command line with what the daemon lists. A run in a workspace takes the project from the workspace, because two projects can have one in the same folder. Folders are compared without the symbolic links in their paths, because the daemon puts a run into the project by any path to its folder, and `/tmp/app` would otherwise start another agent than `/private/tmp/app`. The command line cannot read the links of another computer, so it compares the paths of a remote host as they are. The host's default is read only when the project has no agent, as who may start sessions need not be allowed to read the configuration. Before, a run outside such a project went to the demo agent, whose answer looks like one, and a schedule always to Claude Code.
- What the user picks for a session comes first, as before. On Home such a pick stays with the project it was made for when one of the two projects has its own agent.
- Sessions of such a project change nothing for other projects: the agent and model used last stay as they were. The mode and the thinking level are still remembered, because they belong to the agent and the model and have no place of their own in the project.
- The draft starts in the mode last used with that agent, else in the agent's default. The composer may still hold the mode of the session it showed before, such as full access, and nobody chose that for the new one.
- Once the user has picked something for the draft or typed in it, news from the host leave it alone: every pick is saved on the host, whose answer would otherwise bring the project's agent back.
- An agent that is not ready on the host is passed over in the app, which then starts with what was used last. `kaji run` fails and says why, because a script should not run on another agent without a word.

## Alternatives considered

- **Remembering the agent used last for each project**: a single try with another agent would change what a project starts with, and nothing would show it. The last worktree choice is kept that way, but it costs less to get wrong.
- **A file in the repository**: it would choose for everybody who works on it, also for those who have not set that agent up.
- **A request that asks the daemon for the agent of a folder**: the command line would need no copy of the lists, but a new message on the wire and a second way for older daemons, for a rule that works on what every daemon already lists.
- **Mode and thinking level in the project as well**: two more rows on a page that has many, for what is remembered anyway.

## Consequences

- A child session still takes the agent of its caller, and bots, schedules and swarms the one they name. `kaji schedule create` writes the agent down when it makes the schedule, so a later change of the project or of the host leaves the schedule alone.
- `kaji run` on a host whose default agent is not installed fails and says so. `--provider demo` still runs the demo agent.
- An older daemon does not keep the field, so the app hides the row there and the command says so. An older app that saves a project's settings removes the project's agent, as with every setting it does not know.

## Verification

`TestProjectAgent` and `TestProjectAgentKeepsWhatWasChosen` cover the rules in the app, `TestCLIProjectAgent` and the `TestCLIDefaultAgent` tests the command line against a daemon, `TestAgentForDirIsThatOfTheProject` the rule in the daemon, and the scenario `TestKajiProjectAgent` the project's page, Home and a workspace without a session.
