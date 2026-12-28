# Agent Note: Names of calls are masked and short

Status: implemented

## Problem

Kaji hides the values of saved secrets in what a session records. It did so in the command, the input and the output of a call, but not in its name. Agents that speak ACP name a call by its title, and for a shell command that is often the whole command. A secret in it stayed readable in the conversation, in the search, in the request for approval, in notices and chats, and in the daemon's log.

The same texts came in unmasked on other ways: the title and command of background work, everything a subagent says and does, conversations imported from an agent's own files, and the title an agent gives the session.

A title can also be a script of 100 KB. It was stored, sent and drawn twice, as the name and as the command.

## Decision

- Names are masked where they come in: in the row of the call and in the request for approval. All else, such as the search, notices, chats, the command line and exports, reads those.
- Background work, subagents and imported conversations are masked where the daemon takes them in. What the user wrote stays as it is, as in a conversation held here.
- A name of more than 1,000 bytes keeps its beginning when the command has the rest. It is masked first and cut then, since half a secret would not be recognized. A name that says something the command does not stays whole. For agents that send the command after the title it is cut once the command is there.
- The name in a request for approval is not cut. "Always allow" compares it, and two long commands must not count as one because they begin alike.
- A call without an ID got its title as the ID. It now gets a sum of it.

## Alternatives considered

- Masking in each reader, such as the notices, the chats and the exports: there are many, and a new one would forget it. What is saved would keep the secret.
- Cutting first and masking then, which is cheaper for a very long title: half a secret at the edge would stay readable.
- Leaving out a name that repeats the command: older apps and the chats of bots show the name alone.

## Consequences

- Conversations from before keep what was saved then. A secret that an agent wrote into a command should be replaced by a new one.
- "Always allow" rules for such a title with a secret in it, saved before, no longer match, and the request comes once more.
- A question of an agent that waits for an answer is still sent as the agent wrote it, because the answer goes back under its words. Its row in the conversation is masked.

## Verification

- `TestCallNamedByItsCommandMasksSecrets` looks for the secret in the saved rows, in the session and in all that goes to the clients: for calls with and without a command, for calls being written, for requests, background work, subagents and imports.
- `TestLongCallNameIsKeptOnce` puts a secret across the byte at which a name is cut.
