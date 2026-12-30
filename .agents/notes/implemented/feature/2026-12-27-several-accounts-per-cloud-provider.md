# Agent Note: A cloud provider has several accounts, and the pool spreads over them

Status: implemented

## Problem

A user can have several accounts at one provider, each with credits of its own, and more at another provider. The daemon knew one set of credentials, one region and one budget per provider, and the pool worked with AWS only. Credits in every other account stayed unused, and changing the account meant destroying all nodes first.

## Decision

- **An account is a name under its provider**: `cloud.<provider>.accounts.<name>` in config.yaml, written `gcp/work` in commands, `cloud_pool.accounts`, budgets and events (`CloudAccountRef`). The settings directly under the provider are its default account, whose name is the provider alone. Configurations, stored credentials and ledger rows from before therefore keep their meaning without a migration.
- **A named account takes what it leaves out from its provider** (`CloudAccountConfig`). Each account counts against its own budget. An account that names none gets the amount of its provider, but at most 30 USD: a budget raised to 500 USD for one account would otherwise come again with every account that is added.
- **An account has to be configured before it can be signed in to.** A mistyped name would otherwise become an account with a budget of 30 USD.
- **An account that leaves the configuration keeps its credentials and nodes**, with a budget of 0. Its nodes can still be found and destroyed, its nodes of the pool stop, and it stays listed while it has nodes or had some today.
- **`cloud_pool.accounts` lists what the pool may use.** Without it the pool uses the default account of [every provider that it knows](2026-12-30-queued-work-reaches-every-cloud.md), in the order in which [the pool prefers providers](2026-12-29-the-pool-works-with-azure-and-prefers-providers.md). A provider of which `cloud_pool.types` names no machine is left out: a list for AWS alone was valid while the pool meant AWS, and a daemon does not start with settings that are refused. A named account spends nothing by itself until it is listed.
- **Among the accounts of one provider, each new pool node goes to the one with the most of today's budget left**, counting an hour of what runs there. Equal ones follow the order of the list. Across providers, [the pool prefers providers](2026-12-29-the-pool-works-with-azure-and-prefers-providers.md). An account that refuses or fails is left alone for a while (`growWaits`) and the next one is tried at once.
- **The hourly cap holds for all accounts of the pool together; the daily budget and the daily alert hold for each.**
- **The pool also works with Google Cloud**, whose machines the daemon can now stop and start. `cloudPoolDefaults` holds the types and prices of each provider. `cloud_pool.types` stays one list: the names of the providers never overlap (`CloudTypeProvider`).
- **Disks and addresses count at Google Cloud too**, in the pool or not.
- **The ledger's column `provider` holds the account's name.** Rows of a default account look as before.

## Alternatives considered

- **A flat list of accounts, each with a `provider` field**: every account would look the same. Existing configurations and credentials would need a migration, and settings common to a provider would be repeated in each account.
- **All accounts with credentials belong to the pool**: nothing to list. Signing in to an account for one node would then let the daemon spend money there without being asked. [Since 2026-12-30 this holds for named accounts only](2026-12-30-queued-work-reaches-every-cloud.md).
- **Fill the first account before the next**: credits that expire first could be used up first. All nodes would then depend on one account's quota and capacity, and its budget would run out while the others stay unused. An order by expiry needs dates that no provider's API tells for all kinds of credits.
- **The cheapest account first**: it saves money where prices are real. With credits the price matters less than using all of them, and one region would get every node.
- **A budget for the total credit of an account**: closer to what the user has. The ledger holds list prices without traffic and keeps 90 days, so a total would drift away from the provider's own number.

## Consequences

- Images made by `images/build.sh` are in one account. Nodes in others start from plain Ubuntu, which takes some minutes longer.
- Two names for the same credentials have two budgets; nothing notices that they are one account.
- A failure that has nothing to do with the account, such as a setup script that fails, is tried once in each account before the pool waits.
- A daemon from before this change reads a node of a named account as one of the default account and does not find its machine. Destroy such nodes before going back to an older version.
- The budgets of Google Cloud show somewhat higher sums than before, by its disks and addresses.
- The default prices of Google Cloud come from a public price table of December 2026, for Tokyo. They are the most that the pool accepts; the catalog's price is what counts when it can be read.

## Verification

`accounts_test.go` in `packages/daemon/fleet/cloud` covers separate credentials, regions and budgets, an account that leaves the configuration, the spread over accounts, an account that fails, and one that reaches its budget. `TestGCPStopsAndStarts` runs the new calls against a fake API. `cloud_pool_test.go` and `cloud_config_test.go` in `packages/protocol` cover the settings, and `TestCLICloudAccounts` in `apps/cli` the commands. Nothing was run at a real cloud.
