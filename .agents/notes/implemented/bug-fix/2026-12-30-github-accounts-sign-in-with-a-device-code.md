# Agent Note: Connected accounts sign in to GitHub with a device code

Status: implemented

## Problem

[Browser OAuth for external providers](../feature/2026-12-30-browser-oauth-for-external-providers.md) sent GitHub through the web flow with PKCE and no secret. GitHub requires `client_secret` for the exchange of the code, with `code_verifier` too, so the user approved Kaji and then got an error. The stand-in GitHub of the tests accepted the exchange, which hid it.

## Decision

GitHub on the Connected accounts page uses the daemon's one GitHub sign-in, `packages/daemon/repo/githubauth`, with its device flow. `providerauth` has no web flow for GitHub.

- `providerauth.Options.GitHub` is that service. It keeps the token; `providerauth` keeps only a token the user pasted. A sign-in that has just succeeded deletes the pasted one, because a pasted token wins in `git.GitHubToken`.
- `ProviderAuthStartResponse.Device` and `ProviderAuthStatus.Device` carry the code. No callback follows: `githubauth.Options.OnChanged` leads to `provider_auth.changed`.
- Only a client that may start this sign-in, with `daemon.manage` or `workspace.manage`, gets the code of one that waits. Whoever enters it decides which account the daemon signs in to, so a client that only reads learns that a sign-in waits and nothing more (`maySignIn`).
- The client must send `showsDeviceCode`. Without it the daemon refuses with the advice to update, because an older app would open GitHub's page and never show the code. A newer app refuses the web flow of an older daemon for the same reason.
- The page shows the code first and opens the browser when the user asks for it, with the code on the clipboard. Pasting a token stays under Advanced.
- Both dialogs share one client ID: `projects.github_client_id`, then `provider_oauth.github_client_id`, `KAJI_GITHUB_CLIENT_ID` and, for github.com only, `githubauth.DefaultClientID`. One the user enters is kept only after GitHub took it, since the field disappears once there is an ID.
- Client IDs are public. Those of Kaji's own apps belong in the source, in `githubauth.DefaultClientID` and the defaults of `providerauth`, where every kind of build has them.

## Registering the app

The app `kaji` belongs to the organization `yldm-ai`; its settings are at `https://github.com/organizations/yldm-ai/settings/applications/4160609`. GitHub has no API that creates an OAuth app, so an owner does it in the browser:

- The form requires an authorization callback URL. The device flow never uses it, so the address of the website does.
- **Enable Device Flow** must be ticked. Without it GitHub refuses to give a code.
- Kaji needs no client secret. The client ID goes into `githubauth.DefaultClientID`, and `TestTheGitHubAppOfTheBuildNeedsNoSetup` covers what follows from it.
- `kaji project github login --client-id <id>` checks an app before that. It prints the code, and ends signed in only after `GET /user` on github.com accepted the token.

## Alternatives considered

- **Ship the client secret in the app**: keeps the return to the app by itself. Anyone can read it from the binary, and then it is no secret.
- **Exchange the code on a server of Kaji**: keeps the secret and the return to the app. Sign-in would depend on a service that sees every token, while the daemon needs nobody else today.
- **Set the client IDs with the linker in each release**: keeps them out of the source. Five build paths would each have to pass them, and one that forgets does so silently.

## Consequences

- Connecting GitHub needs no secret and works from any device. The user types or pastes a code, and goes back to Kaji by hand.
- Connected accounts and Add project always agree on who is signed in.
- Connecting GitHub needs no setup. Linear and Cloudflare still ask for the client ID of an app of the user. They exchange a code with PKCE and no secret, according to their documentation.
- `githubtest` and the tests of `providerauth` refuse an exchange without `client_secret`, except for a device code.
- No sign-in against github.com has been made with it.
