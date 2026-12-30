# Agent Note: Pi runs through EveryAPI with the model in its environment

Status: implemented

## Problem

Small tasks should go to a cheap model such as DeepSeek through EveryAPI, and Pi is the agent that can run it. Kaji had no provider for that: `pi` itself uses whatever key it finds in the environment, or has no models at all. Setting `command: [everyapi, use, pi, --]` for it failed as soon as a model was chosen, because `everyapi use pi` refuses Pi's own `--model`. A second turn could not work either, since EveryAPI gives each launch a settings folder and deletes it afterwards, with the session in it.

## Decision

- **`everyapi-pi` is a built-in profile** beside those of Claude Code, Codex and Antigravity. It runs the Pi adapter behind `everyapi use pi --`. The adapter looks at the launch command, so a command written by hand gets the same treatment.
- **The model travels in `EVERYAPI_PI_MODEL`**, never as an argument. EveryAPI checks it against the key and does not remember it.
- **Sessions stay in Pi's own store**: the adapter passes `--session-dir` with the folder it also lists sessions from. A session file that is gone is reported as lost, as for Pi itself.
- **Only models of the provider `everyapi` are offered**, by their plain ID. Pi adds the models of each service it finds a key for, and one of those would leave EveryAPI.
- **Cloud nodes** did not offer it at first, because their images did not install Pi. [They come with Pi](2026-12-28-cloud-nodes-come-with-pi.md) since.

## Alternatives considered

- **`everyapi use pi --model <id> --`**: the documented flag, visible in the process list. EveryAPI remembers that choice, so each session would change what the user's own next `everyapi use pi` starts with.
- **The RPC command `set_model` after the start**: needs nothing from EveryAPI. Its failure is ignored by the adapter, and the turn would then run on another model with another price.
- **A session folder of Kaji's own**: keeps Pi's store free of files it did not place. Sessions could then not be found from a terminal, unlike those of the other routed agents.

## Consequences

- `kaji run --provider everyapi-pi --model deepseek-v4.1-flash` works, and later turns continue the conversation.
- The files lie directly in Pi's session folder instead of in its subfolder for the project, so they open by path and are not in the list of `pi --resume`.
- EveryAPI registers its models in Pi with a cost of zero, so these sessions report tokens but no cost, and a budget in USD does not limit them.

## Verification

- `TestEveryAPIPiTurn` and `TestEveryAPIPiCatalogHasOnlyItsOwnModels` in `packages/daemon/agents/providers` use a stand-in that refuses `--model` as the real CLI does.
- By hand on 2026-12-27 on macOS, with Pi 1.12.0 and EveryAPI CLI 3.46.3: a daemon of the built CLI ran a task that wrote a file with `deepseek-v4-flash`, and a second message in the same session was answered from the first. The gateway's log lists the requests under that model.
- Not run: Windows and Linux.
