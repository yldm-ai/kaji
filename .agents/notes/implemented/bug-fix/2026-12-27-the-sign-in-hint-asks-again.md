# Agent Note: The hint about a missing GitHub sign-in asks again

Status: implemented

## Problem

With a `gh` that has no account the Git pane says so. Signing in changes no file of the checkout, so no update of its status follows, and the daemon keeps the answer "no account" for five seconds. The hint had the checkout read once, when it appeared. In Kaji Desktop the Git pane stays open in the side column, so the hint stayed after the user had signed in, until they opened another workspace.

## Decision

While the hint shows and Kaji is the active app, it asks the host every six seconds, and at once when the user comes back to Kaji. It asks for the checkout's status alone. When the forge's part of the answer differs from what is shown, the whole surface is read again, which also brings the pull requests.

## Alternatives considered

- **Reading again when the terminal of the sign-in ends**: misses a sign-in in another terminal or an installation of the command.
- **The daemon watches the configuration of `gh`**: the account may live in the keychain, and each forge has a command of its own.

## Consequences

A user who never signs in has one light request every six seconds while the Git pane is open and Kaji is in front.

## Verification

`TestKajiForgeSignIn` signs `gh` in while the pane is open and waits for the hint to go, in both shells.
