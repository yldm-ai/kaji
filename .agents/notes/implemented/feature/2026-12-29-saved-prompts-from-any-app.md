# Agent Note: Saved prompts open from any app and can be repeated

Status: implemented

## Problem

A saved prompt could only be used from Kaji's composer, so a question that comes up in another app needed the window, the workspace and the prompt's name first. What a prompt was filled in with was gone once it was sent, and running it again meant typing everything again.

## Decision

- A saved prompt can have a key of the operating system on this device. It is an override of the shortcuts like any other (`prompt.<name>` in `ShortcutOverrides`, `ScopeSystem`), so Settings → Shortcuts lists it, resets it, and refuses one that an action of Kaji or another prompt has. It is recorded in the prompt's editor and off until then.
- A key that works in every app needs two modifiers, except the space bar and the function keys. Those with one modifier, such as `mod+c`, belong to the app in front.
- The key opens the prompt's form in the quick task panel (`modals.QuickPrompt` in `screens.QuickTask`): the workspace, the fields, Run. The answer shows in the same panel, as for a quick task. Only keys of prompts that the host on screen has are registered, so the others stay free.
- The host keeps the newest 50 uses of each prompt with fields: the values, the session and the workspace, not the text. A run and an insertion into a message count when a person made them; what agents, bots and the ship button run does not. A session takes its uses along when it is deleted, and a prompt too.
- The form shows the earlier uses behind one button. A press fills the form in again. `kaji prompt history` prints them.

## Alternatives considered

- **A window of its own for prompts, with a list of all runs.** The quick task panel already has the place, the answer and further questions, and a run is a session, which the sidebar and the search have.
- **Keep the history in the app.** It would differ between devices, and the CLI would have none.
- **Keep the rendered text and the answer.** Both are in the session.
- **Run at once without the form when nothing is required.** The panel stands over other apps, so the user has to see which workspace the prompt works in.

## Consequences

- A prompt without fields has no history, as there is nothing to fill in again.
- The selection that a prompt was used on is not kept. The form does not show it, and it would go along unseen.
- A client with read permission only can render a prompt, which then leaves no trace in the history.
