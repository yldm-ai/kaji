# Agent Note: Read aloud asks no service that nobody chose

Status: implemented

## Problem

The daemon takes the OpenAI voice service for speech as soon as it finds an `OPENAI_API_KEY`. Reading a reply aloud followed that, so a key that was put into the environment for an agent sent the text of every reply that was read aloud to OpenAI, at the user's cost, while the decision said that the text stays on the device unless the user set up a voice service.

## Decision

- Reading aloud is a speech site of its own, `readAloud`. It has the voice settings of voice mode, but the voice service counts only when it was set up for speech: the provider or the address of the voice output in the settings, `KAJI_VOICE_TTS_PROVIDER` or `OPENAI_TTS_BASE_URL`. `OPENAI_API_KEY` and `OPENAI_BASE_URL` alone do not count. Once the service was set up, the key is used as before.
- `SpeechStatus.ReadAloud` tells the app what makes the sound on the host, and the request names the site, so the daemon follows the same rule.
- An older daemon does not send that field. The app cannot tell there why the service was found, so it uses the device's own voice and does not ask the service.

## Alternatives considered

- The same rule for voice mode and dictation: people may rely on the key there. They stay as they were.
- A question before the first use of the service: the settings already are the place to choose it.

## Consequences

- A user who had the OpenAI voice for replies by the key alone hears the device's voice now, until the provider is set to `openai`.
- On a device without a voice of its own, a host that has only the key uses its own speech program, or says that there is none.

## Verification

- `TestReadAloudNeedsAServiceSetUpForSpeech` in `packages/daemon/media/speech`, `TestReadAloudAsksNoServiceThatNobodySetUp` and `TestReadingEngine` in `internal/state`.
- The scenario `TestKajiReadAloud` runs with a key in its environment.
