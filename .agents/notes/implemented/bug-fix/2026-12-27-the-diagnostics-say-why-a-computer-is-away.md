# Agent Note: The diagnostics say why a computer is away

Status: implemented

## Problem

When a computer does not answer, the host switcher says why. The diagnostics, which are what a user copies into a report of a fault, only said "error", so the one line that explains the report was missing from it.

## Decision

- The copied report has `connectionError` next to `connection`: what the system or ssh said, or the app itself where it did not even dial. It is empty while the computer answers.
- The diagnostics of the desktop and of the phone show the reason below the state of the connection, and nothing when there is none. Where the app knows what the user has to do, that text stands there, as in the host switcher (`ConnReason` in `apps/kaji/internal/ui/modals/forms/dialogs_workspace.go`).

## Alternatives considered

- **The text of the host switcher in the report too**: it is in the user's language, which who reads the report may not know.
- **A log of the last attempts**: each computer has one address, so all attempts of a row fail for the same reason, and the last one is what counts.

## Consequences

- The reason can name the address of the computer. It has no password: `dialWebSocket` cuts it out of the address, tokens go in a header, and the errors of an AnyTLS link do not repeat the link.
