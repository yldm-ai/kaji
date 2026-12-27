# Agent Note: The cloud pool covers several clouds, each within its own budget

Status: implemented

## Problem

The pool worked with AWS only. Every node at Google Cloud needed somebody who accepted its price, and when the budget of AWS was used up, or AWS had no machine, work waited although the other account had room. Google Cloud could not simply be allowed: its machines could not be stopped by the daemon, which is how [the pool holds a budget](2026-12-26-the-cloud-pool-works-within-a-budget.md) without losing work.

## Decision

`cloud_pool.clouds` lists the clouds that the approval covers, `aws` and `gcp` so far. Waiting work gets a node at the cheapest of them that can take one.

- **An approval covers what it showed.** Without `clouds`, an enabled pool covers AWS only, because that is what was approved before. `kaji cloud pool enable` writes the list. It approves every cloud when nobody chose any, and keeps a choice that is in the settings. `enable gcp` adds one to a pool that is on, and `disable gcp` takes it out.
- **Nothing is shared between budgets.** The daily budget (`cloud.<provider>.daily_budget_usd`), `hourly_cap_usd` and `daily_alert_usd` hold for each cloud on its own. A cloud whose budget is used up stops its own nodes only. The command shows the sum of the daily budgets, as that is what the user risks.
- **The cheapest cloud comes first**, by the list price of its usual machine with disk and address. Clouds that cost the same come in the order of `clouds`. One that has no credentials, no room or no machine is left alone for a while, with a reason of its own, and the same request goes on to the next. New credentials end that wait.
- **Prices belong to a cloud.** Those of AWS stay at the top of `cloud_pool`, where existing files have them, and those of Google Cloud are in `cloud_pool.gcp`.
- **Costs count at both clouds even when the pool does not cover one**, disk and address included, so the budget of a node does not change with the approval.
- **A start at Google Cloud waits for its operation.** A zone without capacity accepts the request and fails later; the node would otherwise wait for a machine that never starts.
- `kaji cloud create` without a provider chooses in the same way. A zone, network or type that no cloud of the pool has goes to the first one.

On the wire, `pool.clouds` has each cloud with why it gets no node now. `pool.provider` stays and names the first one, for older clients, and `pool.blocked` is set only when no cloud can take a node.

## Alternatives considered

- **Extend existing approvals to Google Cloud**: nobody would have to do anything. It would double what the daemon may spend without a question, in an account that nobody approved.
- **One budget for all clouds**: one number to remember. The accounts are paid separately, and one cloud could use up what was meant for the other.
- **Take turns, or fill the cloud with the most budget left**: spreads the load. It costs more for the same machine, and nothing is gained by it as long as either cloud can take the work.
- **One list of types for both clouds**: shorter. A list that somebody wrote for AWS would leave Google Cloud without any type, and the name alone would have to tell the cloud.

## Consequences

- With the defaults, both clouds together can cost 530 USD a day: 30 at AWS and 500 at Google Cloud, the amounts the owner of the project set. The hourly cap of 3 USD keeps the pool alone at 72 USD a day at each, so the rest at Google Cloud is for nodes that somebody approves.
- The default budget of Google Cloud holds without the pool too, for nodes that are approved one by one.
- A price list for another region has to be set for each cloud. A type that costs more than its list says is refused, and the work goes to the other cloud.
- A cloud is chosen by the price of its usual machine, not by the size: a small type at one cloud wins over a large one at the other.
- An approved node at Google Cloud reserves slightly more of its budget than before, since its disk and address count now.
- A third cloud needs prices in US dollars, `Pauser`, and an entry in `CloudPoolProviders`.

## Verification

`pool_test.go` in `packages/daemon/cloud` runs two clouds with a fake clock: one full, one failing, one without credentials, and an approval from before. `TestGCPStopAndStart` covers a zone without capacity. The default prices of Google Cloud agree with a public copy of its price list. No test has used a real Google Cloud account.
