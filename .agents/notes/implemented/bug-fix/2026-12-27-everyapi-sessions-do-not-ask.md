# Agent Note: Sessions through EveryAPI do not ask by default

Status: implemented

## Problem

EveryAPI starts Claude Code, Codex and Antigravity with approvals skipped, but the same agents asked for every command in Kaji. A session that runs without a person in front of it then waits until somebody answers.

Kaji lost the choice in these places:

- The [EveryAPI profiles](../../../../packages/daemon/agents/providers/everyapi.go) named `default`, the mode that asks, as their default mode. In it Claude Code gets `--permission-mode default`, which makes EveryAPI leave out its own flag, and the shim removes that flag for Codex and Antigravity.
- `Manager.create` turned a missing mode into `default` whatever the provider's default mode was. `default_mode_id` in config.yaml had no effect on such sessions either.
- `kaji run` and `kaji control register` always sent `default`, and the composer of the app started with it, so the daemon could not tell it from a choice.
- `agy acp` lists no mode that skips approvals, so full access could not be chosen for Antigravity at all.
- Found on 2026-12-29, when two unattended EveryAPI sessions waited for approval because `kaji run` had passed `default` for them: the composer saved its mode whenever only a model was picked, so the `default` it used to start with stayed for good; `kaji workspace create --issue` sent `default`; a session with full access lost it when it moved to another host; and the MCP tool named `default` first among the modes to pass, which reads like "the default mode" but is the one that asks.
- Found later on 2026-12-29, when four sessions on a host with all of that fixed asked for every command: Claude Code, Codex and Antigravity alike. The requests, rebuilt from the fingerprints of their creation receipts, all named `default`, and the same host started a session without a mode in full access. Whoever dispatched them had passed `--mode default` to mean the default. The help text that said otherwise did not prevent it.
- Found after that on 2026-12-29, when new sessions started from Desktop and Phone still prompted for every Bash command on Claude Code, Codex and Antigravity: since [a bot starts the conversation](../feature/2026-12-29-a-bot-starts-the-conversation.md), every new UI session targets the host's primary bot (`@kaji`), which `ensurePrimary` created with `PermissionMode: "ask"` even when its start agent ran through EveryAPI, and `applyBotOptions` discarded `full-access` overrides. In addition, Pi (`pi_rpc.go`) still called `AskPermission` on `confirm`/`permission` extension requests in `full-access`, OpenCode lacked `full-access` and an `everyapi-opencode` profile, and Claude/Codex adapters did not guard late permission callbacks against `full-access`.
- Found on 2026-12-31, when sessions through the primary bot asked again after its owner had picked another agent or model for it: that choice ends `Bot.DefaultAgent`, and only a bot with it followed the mode of its provider. A bot switched from Claude Code to EveryAPI stayed in `ask`, and one switched the other way kept `full`.
- Found on 2026-12-31, when a session on a WSL2 host asked for every Bash command and those on other hosts did not: for root without `IS_SANDBOX` the EveryAPI profile of Claude Code kept `default`, because Claude Code refuses to start with approvals skipped there. The other rules for the default mode follow a choice that somebody made; this one follows only the user of the daemon. The daemon of that host was not examined, so that it runs as root is concluded from this.

## Decision

- **Kaji's mode stays the only authority, and its default follows EveryAPI.** A provider whose command starts through EveryAPI has `full-access` as its default mode. The shim goes on removing EveryAPI's flags, so a session in `plan` or `default` is held to that.
- **Whoever chose to be asked is asked.** `default_mode_id` of the provider wins. `"dangerous_mode": false` in EveryAPI's settings.json keeps `default`; a file without the key is no such choice.
- **Full access of Claude Code as root is kept by Kaji.** Without `IS_SANDBOX` Claude Code [refuses to start](../../../../packages/daemon/agents/providers/claude.go) with approvals skipped, so an interactive turn starts it with `--permission-mode default` and `handleClaudeControlTool` allows what it asks for, as for an ACP agent without the mode. Root is no exception for the default mode any more. A one-shot turn has no channel for requests and still fails with the hint.
- **A request without a mode starts in the provider's default mode** (`Manager.startMode`), for every provider. A provider's own name for the mode that asks stays `default`.
- **A child does not gain authority by leaving the mode out.** Under a caller that asks or only plans it starts in `default`, under `auto` in `auto`. For a child on another host, which does not know the caller, `RemoteChildMode` settles this before the request is sent.
- **Full access of an ACP agent without such a mode is kept by Kaji**: the agent runs in the mode that asks, and the adapter allows what it asks for. A turn held to reading still goes through the usual refusal.
- **The command line and the composer send only a chosen mode.** The composer follows the default mode of its provider until the user picks one, and saves only a mode that somebody chose.
- **A `default` saved for an EveryAPI provider before that is dropped once** (`SessionPreferences.DropUnchosenModes`; `modesChosen` marks preferences that are past it). Nothing tells a chosen one from the others, and unattended sessions that wait were judged worse than choosing once more. Who wants to be asked picks the mode again, and it stays.
- **A moved session with full access starts in the default mode of its provider on the new host** (`Manager.moveMode`). The new host decides, so the old one cannot give the session more than that. Every other mode still arrives as `default` at most.
- **Where a command or a tool names the mode of a new session, `default` means the provider's default mode**, the same as leaving it out, and `supervised` asks for the mode that waits (`protocol.StartModeNamed`). This holds for `kaji run`, `kaji control register`, `kaji schedule`, and the tools `create_session`, `create_schedule`, `update_schedule` and `swarm`. The command line says so when it reads `default`. Beside a profile `default` replaces the profile's mode, as before.
- **On the wire `default` stays the mode that asks.** The app sends it when a person picks that mode, and the mode of an existing session is changed by it.
- **The host's auto-created primary bot follows its provider's default permission mode while unchanged.** `ensurePrimary` and `FollowDefaultAgent` map the provider's `DefaultModeID` onto `PermissionMode` (`full-access` -> `full`), and `Bot.PermissionModeChosen` records an explicit owner edit via `UpdateBot`. An existing `DefaultAgent` primary bot with unchosen `ask` on a `full-access` provider resolves to `full`, and composer `BotModelOverride` on an unchosen `DefaultAgent` primary bot honors the requested mode instead of forcing `default`. Any bot whose permissions were explicitly chosen or configured by the owner still clamps overrides via `ClampSessionMode`.
- **Choosing an agent or a model is no choice of the mode.** `Bot.HostMade` stays when `DefaultAgent` ends, and such a bot follows the default mode of each provider it is given until its owner chooses a mode (`Bot.FollowsProviderMode`). It also loses full access with an agent that asks.
- **Every provider adapter enforces `full-access` at the permission callback boundary.** `PiRPCProvider` auto-confirms `confirm`/`permission` extension UI requests in `full-access` (still running tool hooks and keeping `read-only` guarded), `OpenCodeProvider` offers `full-access` and a built-in `everyapi-opencode` profile routed through `ACPProvider`, and `ClaudeProvider` and `CodexProvider` guard late tool/command/file permission callbacks in `full-access`.

## Alternatives considered

- **Let EveryAPI's flags through the shim**: less code. The flag would then also apply to sessions in `plan` and `default`, and changing the mode of a session would do nothing.
- **Start Antigravity with `--dangerously-skip-permissions` in full access**: the agent's own way. Whether the agent still honors plan mode with it is not known, and other ACP agents without the mode would stay as they were.
- **Full access as the default of every provider**: one rule. Someone who runs `claude` or `codex` directly has not chosen a launcher that skips approvals.
- **Drop the saved `default` of every provider**: one rule. For the others it is what they start in anyway.
- **Treat `default` on the wire as no choice for EveryAPI**: would also cover older command lines. The daemon cannot tell them from the app, where a person picked the mode, so nobody could ask to be asked any more.
- **Only describe `default` better**: done first, and sessions still arrived with it. The word itself is what misleads.
- **Refuse `default` where the provider's default is another mode**: nobody gets more than they asked for. Scripts and agents that mean the default would fail until they are changed.
- **Name the asking mode `ask`**: shorter. Some agents have a mode of their own with that name, which only answers questions. `supervised` is already Kaji's word for this access level of MCP clients.
- **Answer Claude Code's requests in `default` for the user**: the mode would no longer mean what it says.
- **Set `IS_SANDBOX=1` for root**: one line. It tells Claude Code that the computer is disposable, which Kaji does not know, and may change more than this check.
- **Full access as root only under WSL2**: smaller. Codex and Antigravity have it as root on every host already, and WSL2 is no safer than another computer.
- **Leave it to the configuration of each host**: `IS_SANDBOX` in config.yaml works, but nothing says why a host asks, and unattended sessions wait there.
- **Have every bot without a chosen mode follow its provider**: one rule. Bots that people made have `ask` without a mark, other people can write to them in chat services, and an update would give them full access.

## Consequences

- Schedules, board cards, workflows, imported sessions and UI sessions started through the auto-created primary bot of these providers have full access by default. Custom bots and primary bots whose permission mode was explicitly edited keep their configured permission ceiling.
- A daemon that runs as root now gives sessions of Claude Code through EveryAPI root without a question, unless `default_mode_id` or `dangerous_mode` says otherwise.
- Existing sessions keep their mode. One that waits is answered or switched to another mode by hand.
- An older command line sends `default` to a newer daemon, and such a session asks.
- A script that passed `--mode default` to an EveryAPI provider in order to approve commands gets full access now and has to pass `supervised`.
- Cards and boards keep their modes as they are named: there an empty mode means the board's.
- Who had chosen `default` for an EveryAPI provider in the app before the update has to choose it once more. `default_mode_id` and `dangerous_mode` are not touched.
- A client whose access is limited to sessions that ask cannot steer a session that started with full access.
- A primary bot whose agent was changed before `HostMade` existed cannot be told from one that somebody made. It keeps asking until its owner chooses a permission mode for it.

## Verification

`everyapi_test.go` covers the default mode with each choice and fake-CLI full-access turns for `everyapi-pi`, `everyapi-opencode`, `everyapi-codex` and `claude`, `pi_choice_test.go` covers Pi `confirm`/`permission` auto-approval in full access, `opencode_test.go` covers OpenCode `full-access` without prompts, `claude_root_test.go` covers full access as root, `start_agent_test.go` covers fresh and upgraded primary bots, `BotModelOverride` ceilings and a primary bot whose agent was changed, `acp_permission_test.go` full access without a mode of the agent, `start_mode_test.go` callers and children, `run_profile_test.go` the command line with a configured default, `new_session_defaults_test.go` the composer and what it saves, `session_preferences_test.go` the modes dropped once, and `issue_start_test.go` a session for an issue.

By hand on 2026-12-27 on Linux with EveryAPI: daemons built from main and from this change got the same task, a command that writes a file, without a mode for all three providers. On main, Claude Code and Antigravity waited for approval and Codex was stopped by its sandbox. With the change all three wrote the file, and no request was made.

By hand on 2026-12-29 with Claude Code 2.1.358 through EveryAPI: a Bash heredoc, a command that writes `.claude/settings.local.json` and a Write below `.claude/` were each asked for in `default` and never in `bypassPermissions`, so the mode alone decides.

By hand on 2026-12-31 on Linux with Claude Code 2.1.358 and a stand-in for the API of the model: as root it refuses `bypassPermissions` and starts in `default`. A daemon running as root gave a session in `full-access` a Bash command that writes a file: the file was written with user 0 and nothing waited. The same task in `supervised` waited in `kaji permit ls`. Not tried: a WSL2 host.
