# Agent Note: Quotas from the agents themselves

Status: implemented

## Problem

Settings > Usage read the quotas with the sign-ins it found in the agents' files. Where that did not work it showed nothing, although the agent on the same computer knew:

- Claude answers with weekly limits of Opus and Sonnet too, which were dropped.
- Claude Code notes the last limits it has seen in its own settings. They were not used when its sign-in was in a keychain that asks first, or when the provider refused to be asked again.
- Codex can keep its sign-in in the system's keychain, and renews an expired one only when it runs. Kaji said "not signed in" or "expired".
- Antigravity was read only after a click on refresh.

## Decision

- The limits of one model carry the name of that model in a new optional field, are listed with the others and can be pinned, but are not in the sidebar by themselves. A session that waits for a limit to reset leaves out the windows of other models, since a used-up Opus week would let a Sonnet session wait for days.
- When Kaji cannot read Claude's quota, the note in the `.claude.json` of that account fills in. It keeps its time, the newer one of the note and Kaji's own last reading counts, and a note older than 15 minutes is shown like a reading that is not newer. A note of an account that signed out, or from before the reset, is not used.
- When Kaji has no Codex sign-in that works, it asks Codex: `codex app-server` with `account/rateLimits/read`, at most every 15 minutes, or when the user refreshes. EveryAPI profiles are left out, because their models do not count against a Codex plan.
- Antigravity is read by itself when one of its conversations went on since the last time, at most every 15 minutes, and for the first time only when it was used within a day. An agent that was just used is signed in, so this opens no login. Its own updater stays off during the call.

## Alternatives considered

- **Always ask Codex instead of its endpoint**: one way instead of two. It starts a process for every reading, and most sign-ins are files that work.
- **Take Claude Code's note first and ask the provider only when it is old**: fewer requests. Kaji's own reading would then jump back to older numbers.
- **Read Antigravity at a fixed interval**: each reading makes its backend count anew, for a quota that did not change while nobody used it.

## Consequences

An older app shows the new windows under their names, because they are ordinary windows. An older daemon sends none of them. Claude Code writes its note only now and then, so on many computers there is none.

## Verification required

`TestClaudeNotesItsOwnUsage`, `TestCodexIsAskedWhereItsSignInIsOutOfReach` and `TestAntigravityIsReadAfterItWasUsed` go through the cases above with stand-ins. `TestCodexTellsItsOwnUsage` speaks to a stand-in of `codex app-server`, and `TestUsageLimitIgnoresTheWindowsOfOtherModels` covers the wait for a reset.
