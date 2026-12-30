# Agent Note: A used-up quota is not an expired sign-in

Status: implemented

## Problem

On 2026-12-28 three sessions on a cloud node failed with "your session expired — run 'everyapi auth login' again", and placement kept sending work there. The node's token was valid for three more months. Its quota of 50 USD was used up. The gateway answers 401 for such a token, the `everyapi` CLI calls every 401 an expired session and deletes the key from its file, and nothing in Kaji looked at a quota after the token was issued.

A connected host whose key was deleted this way was in a similar trap: Kaji took the emptied file for a sign-in of the user and left it alone, and a host whose file was gone got a new token with a new quota.

## Decision

- **The issuer watches.** `packages/daemon/fleet/nodecreds/quota.go` reads what each token in `node_credentials` has left, with `everyapi token list` and `token show`: every 5 minutes, every minute once one is low. The record already holds cloud nodes and connected hosts, so both are covered, also while `node_credentials` is off.
- **Three steps**, as shares of the token's own quota: a quarter is `low`, a tenth `nearly_used`, nothing `used_up`. Each step down publishes one event, `auth.quota_low` or `auth.quota_used`. The step is saved in the record, so a restart repeats nothing.
- **Placement leaves out** a host from `nearly_used` on. A tenth is kept for the sessions that already run there. Naming the host still works.
- **The node is told** whether its quota is used up (`node.credentials.quota.request`), and its providers say so in the session's error. Before it was told, the error names a used-up quota as one of the reasons. The sign-in of a user is left out of this, since it can expire.
- **No quota that the settings have is raised, reset or issued anew.** It is the user's money. Without one in the settings, which is the default, [the limit is taken off](../feature/2026-12-29-node-tokens-have-no-limit-of-their-own.md). A token that exists is never replaced because its key is missing: the node gets the same key back if there is quota left, and nothing if there is none or if the account does not answer.
- **After the user raised a quota**, the issuer puts the deleted key back, over SSH on a cloud node, and only then lets placement choose the host again.

## Alternatives considered

- **Renew the token before it expires**: it had not expired.
- **Refill the quota by itself, up to a maximum**: sessions would go on. The limit would then no longer be what the user agreed to spend.
- **Move running sessions to another host**: their working copy is on the node, and the user can move one by hand. New work goes elsewhere.
- **Have the node ask for its own quota**: it knows at once. Its key may not read the account, and must not.
- **Recognise the case from the 401**: the gateway's answer is the same for a revoked, an expired and a used-up token.

## Consequences

- One expensive session can spend the last tenth between two looks. Its error is then the general one until the next look.
- Running sessions fail at zero and are continued by hand after a raise.
- A daemon on a node that predates the request keeps the old error text; events and placement work without it.
- A token at the end of its 30 days is still followed by the next one with its own quota, as the setting says. A cloud node has one token for its life.
- The parsing depends on the shape of what `everyapi token show` prints, not on its words. The language in the settings of the CLI wins over `EVERYAPI_LANG`, and there is no JSON output. Until 2026-12-29 only English was read, so with a CLI set to Chinese no quota was ever seen: two nodes ran out without a warning and went on getting work. The gateway's `/api/usage/token/` answers in JSON but refuses a cloud node's token from any address except the node's. When the output cannot be read, the last known state stays and the log says so.

## Verification

- `packages/daemon/fleet/nodecreds/quota_test.go`: the steps, one event for each, a restart, no other token while the quota is used up or the account is silent, the same key after a raise, cloud nodes.
- `packages/daemon/fleet/cloud/everyapi_test.go`: the output of `token show` as read from the real token on 2026-12-28, the quota line in all eight languages of the CLI, that only reading commands run, and that a user's sign-in on a cloud node stays.
- `TestPlacementLeavesOutAComputerWithoutQuota` in `packages/daemon/server` runs two daemons from the issue of a token to the event, the placement and the message to the node.
- `TestARefusedTokenOfANodeIsNotCalledAnExpiredSession` in `packages/daemon/agents/providers` covers the error text.
- Not run: a node at a real cloud whose quota is raised. No live token or node was changed.
