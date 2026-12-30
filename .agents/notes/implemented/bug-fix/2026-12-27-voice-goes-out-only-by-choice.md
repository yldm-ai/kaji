# Agent Note: What is said and heard goes out only by a choice

Status: implemented

## Problem

An `OPENAI_API_KEY` that was put into the environment for an agent made the daemon use OpenAI for speech. Reading aloud stopped following that first. Voice mode still did, and spoke every finished reply by OpenAI. The way back from the device's own speech recognition to the host had the same rule, so the voice could have gone to OpenAI unasked. It was hardly ever taken, though: NSGo reports that a device recognizes no speech at the end of a session and not at its start, where the app looked, so people saw "Listening" and then the framework's error. Where it was taken and the host had nothing to offer, the app showed a recording that did not take place.

## Decision

- All speaking follows the rule of reading aloud: the voice service counts only when its provider or address was set for speech, in the settings, by `KAJI_VOICE_TTS_PROVIDER` or by `OPENAI_TTS_BASE_URL`. That holds for voice mode, the test of the voice and `kaji speech speak`.
- The host that listens in place of the device is a speech site of its own, `dictationStandIn` and `voiceModeStandIn`. A service takes the audio there only when it was set up for speech, which `OPENAI_STT_BASE_URL` and the `KAJI_*_STT_PROVIDER` variables do too. Else the host's own whisper-cli takes it, also when a key is there, as nothing leaves the computer.
- The app asks `CanRecognizeSpeech` before it begins, and also hands over to the host when a session ends as unavailable, or without a model for the language, before anything was heard.
- `SpeechSiteStatus.StandIn` tells the app what would listen. When nothing does, the app does not record, and says in one sentence that recognition cannot start and where to choose another.
- Whoever chose "Server (Whisper)" for recognition, or runs `kaji speech dictate` or `transcribe`, asked for the host, so the key alone still works there.
- An older host does not know the new sites. The app asks it in place of the device only when it uses whisper-cli.

## Alternatives considered

- A question before the voice goes out: it would interrupt the first words, and the settings already are the place for the choice.
- One field in each request that forbids the key: a transcriber gets only the site of a segment, and an older host would ignore the field and send the voice.

## Consequences

- People who relied on the key alone for spoken replies have to make the choice once.
- Dictation on a device without recognition of its own, such as a Linux computer, works through a host with whisper-cli without a setting.

## Verification

- `TestSpeakingNeedsAServiceSetUpForSpeech` and `TestListeningInsteadOfTheDevice` in `packages/daemon/media/speech`.
- `TestSpeakingAsksNoServiceThatNobodySetUp`, `TestStandInSite` and `TestDictationWithoutRecognitionSaysWhatToChoose` in `internal/state`.
