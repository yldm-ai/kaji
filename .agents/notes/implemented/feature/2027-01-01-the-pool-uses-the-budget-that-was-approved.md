# Agent Note: The pool uses the budget that was approved

Status: implemented

## Problem

With daily budgets of 300 USD at AWS and 500 USD at Google Cloud, a day cost 6 and 3 USD while work was queued. Three rules of the pool kept it from using more:

- `cloud_pool.hourly_cap_usd` was a fixed amount that knew nothing of the budgets. 3 USD per hour, the default, are 72 USD per day for all accounts together, and 10 USD are 240 of 800.
- Azure came before AWS for standard work, and before both for light work, so AWS got a node only when two others had refused.
- Work waited 10 seconds before it asked for a node that takes minutes to come up.

Which of them held back that fleet is not known: its settings and its log are on the control computer. A few dollars per day do not reach even the old cap for long, so the cap alone does not explain them.

## Decision

- **Without `cloud_pool.hourly_cap_usd` the cap follows the daily budgets** (`hourlyCapFor`): their sum divided by 24, in whole dollars, and at least 3. What the user approved per day can then be used around the clock. A configured cap holds as it is, also when it is lower.
- **`cloud_pool.prefer` is `aws`, `gcp`, `azure` by default, for every tier.** Light work has no order of its own any more.
- **Work asks for a node at the first look at which no host takes it.** The budgets, the cap and the count of nodes on their way bound what that can cost.

The rest of [the pool's budget](2026-12-26-the-cloud-pool-works-within-a-budget.md) and of [the order of the providers](2026-12-29-the-pool-works-with-azure-and-prefers-providers.md) stays.

## Alternatives considered

- **A fixed default of 10 USD per hour**: simple, and enough for 35 standard nodes. It is too low for 800 USD per day, and more than three times the old one for somebody who approved 30.
- **No hourly cap by default**: the daily budget bounds the cost anyway. A mistake would then use up a day's budget within minutes, before anybody sees it.
- **Keep Azure first for light work**: a small node costs half as much there. The owner wants the credit at AWS and Google Cloud used first, and `prefer` can still name Azure.
- **Keep a short wait for a host that is only busy for a moment**: it saves a node now and then. A node that is not needed goes after its idle time, and the wait delayed every piece of queued work.

## Consequences

- A pool with the three default accounts and budgets has a cap of 4 USD per hour instead of 3.
- A configured cap that is lower than the budgets need still keeps a part of them out of reach. 300 and 500 USD need 34 USD per hour.
- A short burst can make a node that an existing host would have made unnecessary seconds later. It costs its idle time, 30 minutes by default.
- The cap counts the budgets of accounts without credentials too, as settings are resolved without the secrets. Each account's own budget still holds.
- The quota for cores at the provider is the next limit: 30 standard nodes need 120 cores.

## Verification

`TestALongQueueGetsAllItsNodes` lets 60 pieces of work wait and gets 30 nodes in about a minute of a fake clock. `TestPoolGrowsAtAWSThenGCPThenAzure`, `TestGrowGoesByTheTier` and `TestCloudPoolHourlyCapFollowsTheDailyBudgets` cover the order and the cap. All run against fakes. **No node was created at a real cloud**: that needs the credentials on the control computer.
