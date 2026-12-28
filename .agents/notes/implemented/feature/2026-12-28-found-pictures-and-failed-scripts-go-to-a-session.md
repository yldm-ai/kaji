# Agent Note: A found picture and a failed script go to a session

Status: implemented

## Problem

A picture could be drawn on only when it was in the composer or in a sent message. A picture that an agent made, that a tool returned, or that lies in the project had to be saved and attached first. A script that ended with an error left the user to copy its output into a conversation.

## Decision

- **The picture viewer offers the pencil for every picture it has read.** The marked copy and its notes join the message in the main composer; the original stays as it is. Where the composer is behind a file, a short notice says where the copy went.
- **A script whose last run ended with exit code 1 to 127 has the button "Fix with session"**, as failed Git operations have. It sends the command, the exit code and the kept end of the output to the session on screen, or a new one. The output is quoted and called what it is, because a program's output is not the user's word.
- Kaji's daemon passes both on already, so an older daemon serves this too.

## Alternatives considered

- **Starting a session by itself when a script fails**: a script may fail while the user is working on exactly that, and it would spend tokens unasked.
- **Offering the button for every end**: a script that somebody stopped ends by a signal (a shell passes on 128 and its number), and there is nothing to fix.

## Consequences

- `github.com/charmbracelet/x/ansi`, which came in through other modules before, is a direct requirement of the app: it takes the colours out of the output.
- A program that uses an exit code above 127 for an error of its own gets no button.

## Verification

`TestFixScriptPrompt` covers which ends count and what the session is told, `TestMarkedFoundPictureJoinsTheMessage` where the copy goes. The scenarios `TestKajiFoundPictureMarkup` and `TestKajiScriptsConfig` do both in the app.
