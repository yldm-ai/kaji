# Agent Note: An agent uses a video

Status: implemented

## Problem

An agent that is given a screen recording, a talk or a meeting can do nothing with the file: models take text and pictures. `kaji speech transcribe` reads short .wav and .webm files only and gives no times.

## Decision

`kaji video <file>` prints what is said with the time of each line, and writes pictures of the video. They lie on sheets of sixteen with their time in the corner, so that a model sees 32 moments in two pictures and can ask for single large ones with `--at`.

- ffmpeg reads the file when the computer has it, as a process that is only allowed to open the named file. Otherwise nsgo-media reads it with the libraries that the app brings for its own video. Without either, the command says what to install.
- The speech engine is the one that stands in for a phone's dictation. An API key that only happens to be in the environment does not count there, so a recording never goes to a service that nobody chose.
- The sound is cut at its pauses and every line is transcribed by itself. That gives times with any engine, also with those that return bare text, and what was heard so far stays when a later line fails.
- One run takes 64 pictures and twelve large ones at most and transcribes two hours. A longer recording goes on with `--from`.

## Alternatives considered

- Uploading the video to a model that takes video: a new third party for the user's data, and a paid service.
- Shipping the ffmpeg program: tens of megabytes for each platform beside the libraries that are there already.
- An MCP tool: a call may take many minutes, and an agent in a terminal runs a command as well.

## Consequences

The libraries decode a whole sound track into memory, so without ffmpeg a video of more than two hours, or a sound file of more than 64 MB, gives pictures but no transcript. Speakers are not told apart.

## Validation

`TestVideoTranscriptCLI` runs the command against a daemon with a speech service of the test and checks the times of the lines. `TestFFmpegReadsAVideo` and `TestLibrariesReadAVideo` put the same questions to both ways of reading.
