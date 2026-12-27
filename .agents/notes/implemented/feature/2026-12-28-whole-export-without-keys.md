# Agent Note: A whole export, without access keys

Status: implemented

## Problem

An exported conversation held the messages and one line for each tool. The thinking, the commands and their output were left out, so it could not show how something was done; only the command line had everything, as JSON. Both forms, and the answers of bots in chat apps, also carried access keys that had come into a conversation. The daemon masks the secrets it keeps, whose values it knows, and no others.

## Decision

- Saving asks what the file is to hold: the messages, the messages with thinking and tools, or everything as JSON. `kaji session export --full` prints the second. Copying stays the short form, which is what people paste.
- **`protocol.MaskKeys` takes out what shows by its shape**: the prefixed access keys of model services, code hosts, chat services, payment and cloud providers, JSON web tokens and PEM private keys. The place shows the marker of a masked secret, which the app draws as a chip.
- It runs on what leaves Kaji: an exported or copied conversation and what a bot writes into a chat app. The timeline itself stays as it is.
- JSON is masked as text and stays valid, so no field can be forgotten.

## Alternatives considered

- **The rules of gitleaks**: about two hundred rules with a scanner made for repositories and a large tree of dependencies, many of them matching any random text after a word such as "key", which would take commit hashes and IDs out of conversations.
- **Masking words such as "password: …"**: conversations are full of them without a secret.
- **Masking in the timeline**: an agent's own messages would change under the user, and a wrong match would lose text for good. It needs its own decision.

## Consequences

- A key of a service whose keys have no known beginning passes, and so does a password.
- Files that a bot sends are not searched.
- Saving takes one more press.

## Verification

`TestMaskKeys`, `TestConversationMarkdownFull` and `TestConversationFile`; the scenario of long histories saves a file through the question.
