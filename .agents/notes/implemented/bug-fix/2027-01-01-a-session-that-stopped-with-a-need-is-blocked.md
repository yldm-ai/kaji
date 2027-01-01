# Agent Note: A session that stopped with a need is blocked

Status: implemented

## Problem

The digest named two sessions in `needs_input`, both stuck, while `kaji question ls` and `kaji permit ls` were empty. Both had ended their turn and said with `report_progress` what kept them from going on. `SessionHookState` gave such a session the same state as one with a request open.

Both lists also had only the sessions of the daemon that was asked, while the digest counts those of every host. So a real question on a host was missing from them on the control computer as well.

[A late question is checked before it is told](2026-12-31-a-late-question-is-checked-before-it-is-told.md) made the numbers agree by listing these needs in `question ls`. The state still said that an answer was awaited after the session had finished and given its conclusion, and a host without that version still showed empty lists.

## Decision

- **`needs_input` means that a permission request or a question is open**, and nothing else does. So its count is that of `permit ls` and `question ls` by definition.
- **`blocked` is a session between turns that said what it needs**, whatever phase it named, or that ended its reply with a question. `SessionHookState` decides it, so every list agrees.
- **The digest and the status have a list `blocked`** in the shape of `needsInput`, and `session.state` has the state. `question ls` has no reported needs. `question answer` still sends a blocked session the text as a message.
- **On the control computer `question ls` and `permit ls` have the requests of the connected hosts too**, each with its host (`cmdutil.EachAskingHost`). They ask only the hosts that `needsInput` names.
- **`protocol.StateAsks` is true for both states** and decides what is about somebody having to act: `session.question` at once in the lane of the questions, `session.resolved`, `session.stuck` once after `needs_input_after`, routine answers and the inbox.
- **The control center corrects older hosts where their state comes in** (`settledState`): `needs_input` without an open request becomes `blocked`, or `done` without a need.
- **The task ledger keeps blocked sessions in the group of what needs a person.** So did the apps, until [the phone counted only what can be answered](2027-01-01-the-phone-counts-only-what-can-be-answered.md). The ledger also names the need as what blocks the task.

## Alternatives considered

- **Take the needs away when the turn ends**: nothing would be left over. What a worker needs, such as a key, is mostly said in the last step of its turn, and nobody would learn of it.
- **Use `waiting_input`**: no new state on the wire. It has no needs and no time, and the apps count it as done.
- **Only count sessions whose reported phase is `blocked`**: a session that names a need in another phase, or only asks at the end of its reply, would stay the same ghost.
- **A status `blocked` in the task ledger**: it would be exact there too. It changes stored records, the board and the sync with older hosts, and `TaskRecord.Blocked` says it already.

## Consequences

- A control center of an older version does not know `blocked` of a newer host: it shows the state as it is but sends no question for it. Update the control computer first.
- `kaji ls --status needs_input` and `kaji control sessions --needs-input` leave blocked sessions out; `--status blocked` and `--state blocked` have them.
- The count `needs-input` of the task ledger is still more than `needsInput` of the digest, as it has what is blocked or came to a stop.

## Verification

`TestSessionHookStateBetweenTurns` has the states, `TestControlDigestLeavesOutAWaitWithNothingToAnswer` the correction of older hosts, and `TestCLIListsAgreeWithTheDigest` compares the digest, `question ls` and `permit ls` of a control center with a blocked session, an open question and a permission, once on itself and once on a connected host.
