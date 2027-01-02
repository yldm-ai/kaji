# Agent Note: Grok Build is a built-in agent with a pool of accounts

Status: implemented

## Problem

Kaji knew Grok only as a preset of the ACP catalog and as a usage source. The preset had no sign-in check, no further accounts and no way through EveryAPI, so a Grok subscription could not take part in the [local account pool](2027-01-01-local-subscription-account-pool.md). The usage source read a field that Grok's `auth.json` does not have and was off, so it never showed a quota.

## Decision

`grok` is in `builtinKinds` (`packages/daemon/agents/providers/grok.go`) and in `protocol.AccountPoolKinds`, and follows the rules of the pool: accounts rotate by quota, and `everyapi-grok` takes over once all of them are used up.

- **Launch**: `grok --permission-mode default agent stdio`, which speaks ACP. The flag must come before `agent` and is always given. A user's own `permission_mode = "always-approve"` in `config.toml` otherwise keeps Grok from asking in every mode of Kaji. Full access stays the default mode as for the other agents: Grok asks, and Kaji answers.
- **Accounts**: `GROK_HOME` is the folder of an account, `~/.grok-<name>` for a further one. Kaji passes the folder and never the sign-in in it.
- **Sign-in**: `grok models` says "You are not authenticated" and ends with 0 either way, so the words decide.
- **Quota**: `packages/daemon/agents/usage/grok.go` starts `grok agent stdio` for the folder and calls `_x.ai/billing`, an extension of Grok. Grok renews its own sign-in there. No session is opened. It runs at most once every `agentEvery` unless the user asks, and never for a folder without a sign-in.
- **Tools of Kaji**: Grok calls every MCP tool through its own `use_tool`. A permission request counts as one for a tool of Kaji only when the kind, the title and the `variant` that Grok fills in agree with the name, because the model writes the rest.
- **EveryAPI**: `everyapi use grok` puts `--always-approve` first in its dangerous mode. The shim takes it out, as it does for Codex and Antigravity.
- **Cloud nodes**: `sandbox.SignIns` reports an `auth.json` with a key in `~/.grok*` or `GROK_HOME`, so a node that holds a Grok sign-in is refused. The folder that EveryAPI makes for Grok is none of these.
- **Existing installs**: a saved preset with exactly the old command becomes the built-in agent; a command of the user's own stays. The stored first version of `grok-usage-source` is replaced by the second, which is on.

## Alternatives considered

- **A provider plugin, as Antigravity is**: it would stay out of the list for people without Grok. An account of a plugin needs the plugin turned on and a special case in `derivedProvider`, and agents that are not installed are already told apart in the list.
- **`grok -p` for each turn**: simpler to start, but it cannot ask for a permission, and Kaji already has an ACP client that keeps the conversation.
- **Asking xAI's billing address with the token from `auth.json`**: no process to start, but the token expires within hours and Kaji would have to renew it, which can sign the CLI out.
- **`grok usage --json`**: it is documented, but 1.0.122 answers that it cannot show the usage of the plan.
- **Adding Grok to the rotation between vendors (`DefaultProviderFallbackOrder`)**: it would use the subscription more, but changes what happens to sessions of the other agents and was not asked for.

## Consequences

- A Grok subscription is used first and EveryAPI pays only for what is left, without any change to the pool.
- `_x.ai/billing` is not documented. When Grok changes it, the quota shows an error and accounts rotate by last use until a turn fails for the limit.
- The models behind `everyapi-grok` are those of the user's group at EveryAPI, which need not have a Grok model.
- Cloud nodes do not install `grok`, and `everyapi-grok` is not among the default providers of the cloud pool.
- Grok runs `touch` and `mkdir` without asking, whatever the mode.

## Verification

- `packages/daemon/agents/providers/grok_test.go`, `packages/daemon/agents/usage/grok_test.go`, `packages/daemon/fleet/sandbox/signins_test.go`, and the `grok` cases of `packages/daemon/agents/session/account_pool_test.go` and `packages/daemon/server/account_pool_rpc_test.go`.
- Grok 1.0.122 ran through a daemon with `everyapi-grok`: commands, an edit, a tool of Kaji, an approval and a second turn. With a made-up sign-in and a stand-in for xAI's service it read the quota, and a refused turn went on through EveryAPI. A real subscription was not available there.
