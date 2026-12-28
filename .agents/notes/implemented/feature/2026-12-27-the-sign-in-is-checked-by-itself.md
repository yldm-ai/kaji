# Agent Note: The sign-in is checked by itself

Status: implemented

## Problem

An agent that is installed counts as ready. A new user whose Claude Code was not signed in learned that only from the error of the first task. The first-run guide had a button to check the sign-in, which nobody has a reason to press.

## Decision

- The app asks the agent's own command (`claude auth status`, `codex login status`, `everyapi auth status`) when the agent's setup or details open, and on Home and in the last step of the guide for the chosen agent until there is a first session. These commands read a local file, send nothing to a model and cost nothing.
- It runs in the background for at most five seconds and keeps the answer for five minutes. Nothing waits for it. The button still asks at once.
- Only the agent's own words count as signed out: `loggedIn` in the answer of Claude Code, "Not logged in" of Codex, the command to sign in that EveryAPI names. Any other failure, a timeout or an agent without such a command stays "not checked", and then the pages say nothing.
- Claude Code before 2.1.41 has no `auth` command and would take the words for a prompt, so its version is read first.
- A provider with a saved key or a command of its own is not judged, as its sessions may run without this account.
- While the agent is signed out, "Sign in" is the main button of its setup. The connection test, which may cost money, is always a second one, as the wizard has its "Next".

## Alternatives considered

- The connection test by itself: it sends a prompt, which can cost money.
- A check in the daemon, for all hosts: signing in happens in a terminal on this computer, so a remote host would only get a message without a way out. The error of the first task names the agent there. Added later, as an agent that cannot work there was still chosen for bots and placed sessions: see [the note](../bug-fix/2026-12-29-an-agent-without-an-account-is-not-ready.md).

## Consequences

- `golang.org/x/mod`, already used by the daemon, becomes a direct dependency of the app for the version comparison.

## Verification

- `TestReadSignIn`, `TestClaudeAuthNeedsARecentRelease`, `TestAskSignInRunsNoPromptOnAnOldClaude` in the app's state.
- The scenario `TestKajiSignInCheck` with a stand-in for Claude Code, and `TestKajiFirstRunAgent` for an agent that gives no clear answer.
