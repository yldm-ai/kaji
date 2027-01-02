# Agent Note: Refusals of the daemon in the language of the app

Status: implemented

## Problem

The daemon refuses in English, and the app shows what it cannot place. In the Japanese and Chinese interface these came up in everyday work:

- The settings of a board said `gh repo view: no git remotes found` or `failed to run git: fatal: not a git repository`, and pull requests, issues and shipping "no supported forge (GitHub, GitLab, ...) found for this repository's origin remote".
- A text that was to be generated said "structured generation failed: no model is available for metadata generation".
- A commit without changes, a folder that is gone and one without a repository said what git or the daemon calls it.
- Settings > Connection said "a demo daemon does not join a Tailscale network", and an update of the daemon that waits "busy: 2 running session turns".

## Decision

The daemon sends a code and values beside its English text. The app words the code in the user's language with `state.RefusalText`, which `AppState.UserError` asks first, and shows the English text for a code that it does not know and for an older daemon that sends none.

| What was refused | Type on the wire | Codes |
| --- | --- | --- |
| Git, GitHub and other forges | `CheckoutError`, with `forge`, `host` and `retryAt` | `NOT_GIT_REPO`, `FOLDER_GONE`, `NO_FORGE`, `FORGE_UNKNOWN_HOST`, `FORGE_CLI_MISSING`, `FORGE_SIGNED_OUT`, `FORGE_RATE_LIMITED`, `NOTHING_TO_COMMIT`, `NO_IDENTITY` |
| Generated texts | `ProviderError`, with `detail` | `provider_no_model`, `provider_no_answer`, `provider_timeout` |
| The Tailscale node | `TailnetError` | `tailnet_demo`, `tailnet_elsewhere` |

- The English text stays what it was, since the command line, agents and `state.RepairSetting` read it. A client shows the message of a typed refusal, so an error that wraps one is sent with its whole text as the message and with `wrapped` (`protocol.AsCheckoutError`, `protocol.AsProviderError`).
- `RefusalText` does not word a wrapped refusal, so the app shows its English text. The words around it often say what was done before, such as "the card is in the project, but without a status" and "an earlier attempt may have opened the issue", and nothing else would tell. Codes that only their caller words, such as those of a merge conflict or an arena, are worded as before.
- A failure that is kept rather than answered keeps its code too: `BoardIssues.Cause` and `BoardProject.Cause` beside `Error`, and `CreationSnapshot.Cause` for a creation with an idempotency key, whose answer is made from its receipt. The app sends a key with nearly every workspace and chat it starts.
- A command line that is signed out names its server in `host`: the one whose 401 it printed, else that of origin. `SignInCommandFor` then gives the command for a GitLab or GitHub Enterprise of one's own.
- `DaemonRollout.Busy` counts the work that a rollout waits for, and the app words the counts as it does before a restart. The titles of the sessions are left out, because the record is a file.
- `NO_IDENTITY` is a commit on a computer where git knows no name and email. Its text holds the two commands that set them, because Kaji does not make up an author. The title bar has room for a few words, so its failure opens in the dialog with the output, which says the reason first.
- The output of `gh`, `glab` and `tea` is read in one place, `forgeRefusal` in the daemon. What it does not recognise stays as the program said it.
- A caller that has the error must pass it to `UserError`. `NotifyError(err.Error())` loses the code.

## Alternatives considered

- **Reading the English sentences in the app**: it would work with older daemons too, but each client would have to know the words of git, `gh`, `glab` and `tea`, and a new wording would break it unseen.
- **The daemon answering in the language of the client**: it has no texts besides English, one record is shown to clients of several languages, and the command line and agents need the English words.
- **A code of its own for each partial success**: it would be worded in the user's language, but every new wrapper would hide what was done until somebody gave it a code. With `wrapped` a new one is shown whole from the start.
- **Codes for everything the daemon can refuse**: most refusals are met by nobody but a developer. The code is worth its texts where people meet it.

## Consequences

- A refusal that gets a code needs a line in `RefusalText` and a text in each language. Without the line the English text is shown as before.
- A refusal that something wraps is read in English in every language.
- The lanes of an arena that could not start keep only their English text (`ArenaLaneFailure.Error`).
- Messages of git itself, such as those of a switch or a pull that it refuses, stay in English below the button that failed.
- The Japanese and Chinese texts hide the raw words of `gh` for the refusals above. `kaji` and the log of the daemon have them.

## Verification

`TestForgeCLIFailureNamesWhatIsMissing`, `TestCommitSaysWhatIsMissing`, `TestCommitWithoutAnIdentity` and `TestAWaitingRolloutCountsTheWorkInTheWay` cover the codes in the daemon, and `TestASignedOutForgeNamesItsHost` the server. `TestRefusalsKeepTheirCodeOverTheWire` and `TestAKeyedCreationSaysWithACodeWhyItWasRefused` cover the way to a client, `TestAReplyKeepsTheWholeTextOfAWrappedRefusal`, `TestBoardIssuesCLI` and `TestBoardProjectCLI` the whole text of a wrapped one. `TestWhatADaemonRefusesToCreateIsToldInTheUsersLanguage` starts work with a daemon that refuses it, and `TestRefusalsOfTheDaemonAreToldInTheUsersLanguage` and `TestAWaitingRolloutNamesItsReasonInTheUsersLanguage` cover the words, an unknown code and an older daemon.
