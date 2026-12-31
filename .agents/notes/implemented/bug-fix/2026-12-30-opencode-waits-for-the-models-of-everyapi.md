# Agent Note: OpenCode waits for the models of EveryAPI, and cloud nodes have it

Status: implemented

## Problem

`everyapi-opencode` was unavailable on every cloud node with "opencode CLI not found on PATH": `provision.sh` installed the other four agents of EveryAPI only. After OpenCode 2.7.0 was installed on the nodes, each session there still failed:

- OpenCode can answer `session/new` before it has read the providers of its configuration. It then lists only its own free models, with one of them as the current model, and sends the full list in a `config_option_update`. Kaji looked at the first answer alone. It dropped the chosen model without a word, and the catalog showed 9 free models and none of EveryAPI's. A prompt that arrived before the update could have gone to a free model outside EveryAPI.
- EveryAPI names no model when it starts OpenCode without a terminal, and OpenCode takes the first of the list. On the nodes that is `gemini-3.8-flash`, whose stream OpenCode refuses with "OpenAI Chat received content after the finish reason" once it calls tools.

A computer with OpenCode 1.19.5 also showed the provider as ready, because the probe of the version gives up after two seconds and the computer was too busy.

- Found on 2026-12-31 on a node that also compiled, with a load of 8 to 19 on four cores: of four first turns two failed. One had no models of EveryAPI after 10 seconds, and for the other OpenCode refused `session/new` with `CatalogNotReady`, which means that it still reads its providers.

## Decision

- **OpenCode is a tool of the `base` layer**, from the npm package of its platform, which holds the program alone, checked against the registry's checksum. `everyapi-opencode` is among the default `cloud_pool.providers`. As with [Pi](../feature/2026-12-28-cloud-nodes-come-with-pi.md), the sign-in starts it only where it is installed.
- **A session of OpenCode is used once its models are there** (`settledModels`). Through EveryAPI that means that a model of EveryAPI is listed, and the turn fails when none comes within a minute (`everyAPIModelsWait`). With a chosen model it means that this one is listed; if it is not after 10 seconds, a notice names the model that runs instead. The catalog waits in the same way.
- **`session/new` is tried again for up to a minute** while OpenCode says `CatalogNotReady` (`newSession`).
- **Without a chosen model, `everyapi/smart-everyapi` runs** when OpenCode's current model is only the first of the list. Another current model comes from the user's configuration and stays.
- **An OpenCode that the catalog refuses as too old is unavailable**, also when the version could not be probed.

## Alternatives considered

- **Pass `--model` to `everyapi use opencode`**: EveryAPI remembers it as the user's choice for launches in a terminal too.
- **Wait a fixed time after `session/new`**: no list to look at. It is too short on a busy computer and wasted on every other.
- **10 seconds for the models of EveryAPI too**: was the first decision. A turn that would have worked a few seconds later fails for good, and nobody is there to send it again.
- **Leave out the Gemini models**: hides an error of the stream that EveryAPI can repair, and the next model with it would fail again.
- **A GPT model as the default**: worked as well. Its name ages, and it decides what a session costs in place of EveryAPI.
- **OpenCode's own installer in the images**: puts the program into a home folder, and checks no checksum.

## Consequences

- The base image grows by about 270 MB. Nodes that exist already get no OpenCode; `kaji provider install opencode --on <node>` installs it there.
- A `cloud_pool.providers` that is set in `config.yaml` stays as it is.
- Someone who chooses a Gemini model in OpenCode through EveryAPI still meets the error of the stream.
- Where EveryAPI's models never load, the turn fails after a minute instead of 10 seconds.
- A turn whose chosen model is no longer offered starts 10 seconds later.

## Verification

- `TestEveryAPIOpenCodeWaitsForItsModels`, `TestOpenCodeWaitsLongerForEveryAPIThanForAChoice`, `TestOpenCodeModelKeepsAChoice`, `TestOldOpenCodeIsUnavailableWhenOnlyTheCatalogKnows` and `TestSignInStartsPiAndOpenCodeWhereTheyAreInstalled`.
- By hand on 2026-12-30: the ACP traffic of a session on an AWS node showed the short list, then the full one. There `smart-everyapi`, `gpt-6-luna` and `gpt-5.6-luna` finished a turn with tools, and two Gemini models failed.
- Not run: an image build.
