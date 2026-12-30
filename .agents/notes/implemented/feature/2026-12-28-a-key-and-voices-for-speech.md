# Agent Note: A key and voices for speech

Status: implemented

## Problem

The speech service had fields for its addresses, but its key came only from an environment variable of the daemon, which an app started by the system hardly ever has. The voice was a text field, so people had to know the names.

## Decision

- Settings > Voice has a key field, and `kaji speech key set|rm` does the same. `speech.key.set.request` gives the key to the daemon, which seals it like its other secrets, hides it in every output and never returns it. `SpeechStatus.KeySet` tells that there is one. The app does not keep it.
- A key belongs to the servers whose addresses are chosen when it is entered, or to OpenAI without such a choice. It goes to no other server: after a change of the address it has to be entered again. This also keeps the key of another service away from OpenAI, which is still asked for the part that has no address.
- Entering a key for speech is a choice of the service, so it speaks and listens then without a provider in the settings. That is the difference to an `OPENAI_API_KEY`, see [what is said and heard goes out only by a choice](../bug-fix/2026-12-27-voice-goes-out-only-by-choice.md).
- The key named for one engine in config.yaml comes first, then the entered one, then the variable of the environment.
- `speech.voices.request` lists the voices of the service that speaks. OpenAI has no request for that, so its voices are a list in Kaji, shorter for the `tts-1` models. Another service is asked at `/audio/voices` beside its `/audio/speech`, as several compatible servers have it. Without a list the text field stays.
- `kaji speech voices` prints them, and `kaji speech say --voice` tries one.
- The test is the one that was there: "Test" in Settings > Voice speaks with what is saved.

## Alternatives considered

- The key in config.yaml: the file is read by clients and copied by people.
- A key for listening and one for speaking: the fields have one service in mind, and `apiKeyEnv` of each engine is there for two.
- A list of voices per known service in Kaji: it would be out of date soon, and the voices of an account are not in it.

## Consequences

- With two addresses on two servers, both get the key.
- An older daemon shows no key field, and the voice stays a text field.

## Verification

- `TestEnteredKey` and `TestVoices` in `packages/daemon/media/speech`, `TestSpeechKeyStaysOnTheHost` in `packages/daemon/server`, the scenario `TestKajiSpeechKeyAndVoices`.
- Not tried: a real speech service.
