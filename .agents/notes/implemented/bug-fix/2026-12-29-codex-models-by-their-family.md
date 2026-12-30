# Agent Note: A Codex model can be named by its family

Status: implemented

## Problem

Dispatching work to Codex with "model 5.6" failed in two ways, both seen on 2026-12-29 with Codex 0.180.0 through EveryAPI:

- `5.6` and `gpt-5.6` are no model IDs; the models are `gpt-5.6-sol`, `gpt-5.6-terra` and `gpt-5.6-luna`. Kaji passed the name on as it was, and the gateway answered with status 503, "no channel for this model". That counts as a passing failure, so the turn was tried again for more than three minutes before another provider took over.
- `gpt-5.6-sol` and `gpt-5.6-terra` are in the list of `model/list`, but the service refused them on every routing group: "The 'gpt-5.6-sol' model is not supported when using Codex with a ChatGPT account." Nothing said which models work.

## Decision

`packages/daemon/agents/providers/codex_models.go` chooses the model once the app server of the turn runs.

- A name that is not written like a full ID (`gpt-<version>-<variant>`) is looked up in `model/list` of that app server: first as an ID, also in the spelling of a label ("GPT 5.6 Sol"), then as a family, of which the first listed model runs.
- When the service refuses the picked model before it did anything, the turn starts again in a new app server with the next model of the family, and a notice says so. `TurnResult.Model` names the model that answered. A compaction does the same, as it runs on the model of the session too.
- A model named in full is never replaced. Its refusal stays the error of the turn, as [automatic provider fallback](../feature/2026-12-28-provider-rate-limit-fallback.md) wants for errors of the model selection, and lists the other models Codex offers.
- A name that matches nothing goes to Codex unchanged, since a provider of the user's own may know it.

## Alternatives considered

- **A table of names in Kaji**: wrong with every new model, and the list differs between an account of OpenAI and a gateway.
- **Resolving the name when the session is created**: the catalog may not be read yet, sessions come from the app, the CLI, MCP, schedules and boards, and a model refused later would still need a second choice.
- **Another variant in place of a refused full ID**: the user chose that one, and the variants differ in ability and price.
- **A second `turn/start` in the same app server**: events of the refused turn can arrive late and end the new one, and the thread would hold the prompt twice.
- **Hiding refused models from the list**: a refusal depends on the accounts behind the gateway and can end at any time.

## Consequences

- A session that names a family keeps that name, so a refused first variant costs each of its turns a few seconds again.
- A resumed thread holds the prompt of the refused try, as with every turn that is tried again.
- `codex exec`, used only when the app server does not start, gets the name as it is.
- Whether the gateway runs a listed model is outside Kaji.

## Verification

`TestCodexModelByItsFamily` covers the spellings, the next variant after a refusal, a refused family and a refused full ID. `TestCodexCompactsWithAModelOfTheFamily` covers compaction.
