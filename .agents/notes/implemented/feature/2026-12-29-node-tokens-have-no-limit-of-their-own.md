# Agent Note: Node tokens have no limit of their own

Status: implemented

## Problem

Every EveryAPI token that Kaji issued to a cloud node or connected host could spend 50 USD. Nobody had chosen that amount: it was a constant in `packages/protocol`, once for cloud nodes and once for connected hosts. Nodes that work all day reach it within days. Their sessions then fail and placement leaves them out, although the account has credit. The owner of the fleet asked on 2026-12-29 for no limit on any node, existing ones included.

## Decision

- **No limit is the default.** `everyapi_quota_usd`, under `cloud.<provider>` and under `node_credentials`, means no limit when it is absent or -1 (`UnlimitedEveryAPIQuotaUSD`), no token when it is 0, and a limit in US dollars above that. -1 is there so that an account can go without the limit of its provider.
- **Tokens that exist lose their limit too.** The look at the quotas in `packages/daemon/fleet/nodecreds/quota.go` takes the limit off a token when the settings that apply to its node have none. The token keeps its key, its address and its end. One that was used up is enabled again, and its node gets the key back before placement chooses it. This needs no command: it happens at the first look after the control computer runs this version.
- **A limit in the settings stays a limit.** It is watched as [described there](../bug-fix/2026-12-28-a-used-up-quota-is-not-an-expired-sign-in.md), and Kaji never raises it.
- **A limit that somebody sets in the account by hand** on a token without one is left alone. Only its end is noticed.

## Alternatives considered

- **A higher default, such as 500 USD**: it still bounds a leaked token. It is again an amount that nobody chose, and long-lived nodes reach it later instead of never.
- **Change the default for new tokens only**: no existing token is touched. The nodes that fail now would go on failing, a cloud node for up to 90 days.
- **Replace limited tokens with new ones**: needs no command that changes a token. Running sessions hold the old key and would still fail.

## Consequences

- A leaked or runaway node token can spend all credit of the account. What bounds it is its end, the address limit of cloud nodes, revocation with the node, and the credit itself. Whoever wants a limit sets one.
- A configuration that names an amount, for example from `kaji host credentials enable --quota 50`, keeps it until it is set to -1 or removed.
- An older CLI shows no line about the token in a quote, since it only knows amounts above zero.

## Verification

- `packages/daemon/fleet/nodecreds/quota_test.go`: the limit of a connected host and of a cloud node is taken off with the same key, a limit in the settings stays, a failure is tried again, and a daemon that is not the control computer changes nothing.
- `packages/daemon/fleet/cloud/everyapi_test.go`: the commands of the everyapi CLI that issue a token without a limit and take one off.
- Not run: a token of the real gateway. That `token enable` is needed for a used-up one follows from the status "Exhausted" that the CLI knows.
