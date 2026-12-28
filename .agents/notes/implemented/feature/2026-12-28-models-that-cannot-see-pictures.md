# Agent Note: models that cannot see pictures

Status: implemented

## Problem

Kaji's own agent claimed for every model that it takes pictures and sent them along. A service answers such a request to a model without eyes with an error, or drops the picture without a word, and the model then guesses.

## Decision

- Whether a model takes pictures is known, not known, or said by the user (`AgentModelDefinition.Pictures`, `ModelFacts.Pictures`). The model lists of Anthropic, OpenRouter, Vercel and Mistral tell it, and so does Ollama. What the user says comes first.
- A model of which nobody knows gets the pictures as before. One that is known not to take them gets none: it is told that there are pictures and where, and the conversation says so.
- The composer warns before such a message is sent, and the settings and `kaji provider models` name the models.
- The user can choose a model of the same service that describes pictures for the others. Its words stand in the tags of untrusted text, as it quotes what is written in a picture. It is one short turn without commands before the real one, its cost counts for the turn, and its words are marked as another model's.

## Alternatives considered

- **A list of models that see, by name**: it ages with every release, and a wrong entry would take pictures from a model that can use them.
- **Refusing to send**: the file itself is often enough, such as a picture that only has to be moved into the project.
- **Another agent or service as the describer**: it would send the user's pictures to somebody they did not choose for this conversation.

## Consequences

Models of OpenAI's own service are not known, as its list does not tell. Only pictures attached to a message are described, not those a tool returns. Other agents know their models themselves and are left alone.

## Verification required

`TestKajiReadsWhichModelsTakePictures`, `TestKajiSendsPicturesOnlyToModelsThatTakeThem`, `TestComposerWarnsOfUnseenPictures`, `TestCLIAddsAnotherModelService`, `TestKajiAgentSetup`.
