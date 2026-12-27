# Agent Note: Off turns a model's thinking off

Status: implemented

## Problem

Many models think unless a request tells them not to. "Off" must therefore reach the model as a word of its own, and in some places it could not:

- **Kaji's own agent** offered low, medium and high only. Whoever used it with DeepSeek, GLM, Qwen or Doubao had no way to stop the thinking.
- **Models of Ollama** got the level in the way of the service that made the model, by its name (`enable_thinking` for a `qwen3`), which Ollama does not read. No level had any effect there.
- **ACP agents** give each model levels of its own, and a model that is switched to starts with one of them. The level was compared with the model of before, so "off" was not sent when that one was off already, and the new model went on thinking. A level that the model does not have was dropped without a word.

Kaji's own agent also had no rule for when a task is over. A capable model can go on checking and improving long after the work is done.

## Decision

- Kaji's own agent has the level Off. `nsgo-agio` says it in the word of each protocol and service, and asks a model that refuses the word once more without it (`thinkingOff` there).
- A model of Ollama is told by Ollama's own field, whatever its name is, also with a context that its owner chose.
- A model that thinks although the session is off is noted in the conversation, once and not in each turn. This is seen from what the model does, so it does not matter whether the model, the gateway or Kaji ignored the word.
- For an ACP agent the level is set after the model, against the levels that the agent then names. One that is missing is noted with the one in use, as for Pi and OMP.
- Kaji's own agent is told to size its work to the request, to stop once that is done and checked, and to mention further ideas instead of doing them.

## Alternatives considered

- Hide Off for models that are known to always think. Rejected: the names of models behind gateways say too little, and such a list is out of date soon. The note tells it for the model that is in use.
- Off as the default. Rejected: most models are chosen for their thinking.
- Offer Off for Claude Code and Muse. Not done: Claude Code has no such level for `--effort`, and Muse's own clients leave its `none` out. Kaji shows no Off there, so nothing is promised that does not hold.

## Consequences

- A session with Kaji's own agent at Off makes one request more when the service refuses the word.
- How many steps the rule for ending saves was not measured.

## Verification required

- `TestThinkingOffIsSaid` and the table of services in `nsgo-agio`: the fields that reach a server for each protocol, and a server that refuses them.
- `TestKajiAgentTurnsThinkingOff`: an Ollama whose model is named as Qwen's, with both ways to its context, and the note for a model that thinks all the same.
- `TestACPThinkingLevelFollowsTheModel`: an ACP agent whose models have levels of their own.
- No real DeepSeek, GLM, Qwen, Doubao or OpenAI account was used. The fields come from the documentation of the services.
