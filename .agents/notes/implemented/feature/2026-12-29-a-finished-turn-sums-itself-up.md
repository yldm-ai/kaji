# Agent Note: A finished turn and its session sum themselves up

Status: implemented

## Problem

A reply told its time, tokens and cost on the desktop only, and nothing told the tool calls or the speed. `kaji ls` and the digest of the control center said nothing of what a session took. `SessionSnapshot.Usage` cannot fill that gap: its tokens are those of the last turn and its cost is the provider's running counter.

## Decision

The daemon counts. `recordUsageLocked`, where every turn and compaction ends, adds the turn to `SessionSnapshot.Work`: the last turn and the total of the session, each a `WorkSummary` of time, tool calls, tokens and cost. The reply that ends a turn also carries `turnToolCalls`.

- The desktop shows the summary under the reply, with the session's total in its tooltip. The phone shows it as a line under the reply, with the total in the details sheet. `kaji ls`, `kaji inspect`, `kaji control sessions` and `kaji control digest` print the total.
- Nothing is estimated. A turn whose provider reported no tokens or no cost sets `tokensUnknown` or `costUnknown`, which stays on the total. The command line then writes "unknown" or a plus sign, and the apps leave the number out or write "at least".
- The speed is output tokens divided by the whole time of the turn, with tools and waiting for the user. It is not the speed of the model, and it is not shown when some tokens are unknown.
- A session from before the count, an imported one, and one whose daemon crashed in a turn are `partial`: their total says "at least".
- A rewind takes away the last turn but not the total, as that work was paid for. A moved session takes its count along, and a fork or a copy begins at zero.
- A compaction counts toward the total and is not a turn.

## Alternatives considered

- **Sums from `usage_records` on request**: the table has tokens and cost of old turns too, but neither time nor tool calls, and every list of sessions would have to query it.
- **Sums from the timeline in each client**: a client holds only the newest page of a conversation, and the command line holds none.
- **The speed over the time the model writes**: providers do not report that time, so it would be an estimate.

## Consequences

- One turn without a reported cost marks the session's total for good.
- The tool calls and the time of subagents are not in the count. Their tokens and cost are, where the provider includes them.
- The numbers of the demo agent are made up, as everything it says.
- A turn that ends without a reply has no line in the conversation. Its numbers are in `Work`.
- An offline host's sessions have no summary in the digest.

## Verification

`TestSessionSumsUpItsTurns` covers retries, several turns and an unknown cost, `TestSessionFromBeforeTheCountIsPartial` older sessions, `TestWorkSummaryPlain` the text of the command line, and `TestTurnSummary` that of the apps.
