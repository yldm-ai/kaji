# Agent Note: What was written for a question comes back

Status: implemented

## Problem

A question can go away while the user writes the answer: the agent was stopped, the turn ended, or somebody answered on another device. The form disappeared, and so did the text.

## Decision

`openAnswers` notes for each question of the active host what the user wrote and which session it belongs to. When the question leaves the session's list without this app having answered it, the text goes into the message box of that session if the box is empty, and to the stash otherwise. A toast says where it is. Nothing is sent by itself. Picked options are not text and are left out, and what was typed into a field for a secret is dropped, since the message box and the stash keep their text on disk.

While an answer of this app is on its way, its entry is taken out, and it is put back when the host refuses it.

## Alternatives considered

- Keep the form open and greyed out: it blocks the slot for a question nobody waits for any more.
- Send the text as a message: the agent may have gone on with something else, and the user did not ask for it.

## Consequences

The stash holds an entry the user did not stash; its time and session are those of the question. Questions of other connected hosts, which are answered from Home, keep their former behaviour.
