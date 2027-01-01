# Agent Note: The pool works with Azure and prefers providers in an order

Status: implemented

## Problem

A node could be created at Azure by hand, but the pool could not use it: it did not know what Azure's disks and addresses cost, could not stop its machines, and nodes there came without tools, so no agent worked on them. Credits at Azure would stay unused. The pool also spread nodes by the budget that is left, so with equal budgets it left Google Cloud after the first node, although the user wants to use up one provider before the next.

## Decision

- **Azure is a provider of the pool** (`CloudPoolProviders`), with types, prices and a default region of its own. The adapter keeps one resource group for each node, as before.
- **`cloud_pool.prefer` orders the providers**: `aws`, `gcp`, `azure` [by default](2027-01-01-the-pool-uses-the-budget-that-was-approved.md). The accounts of a later provider get a node only when those of an earlier one have no budget, credentials or machine. Among the accounts of one provider the one with the most of today's budget left goes first, as in [several accounts per provider](2026-12-27-several-accounts-per-cloud-provider.md). Providers that are not listed come last and share by budget, so an empty list goes by the budget alone.
- **Without `cloud_pool.accounts` Azure is in the pool**, like the other two, [configured or not](2026-12-30-queued-work-reaches-every-cloud.md). One without credentials is passed over.
- **A stop deallocates.** A machine that is only shut down costs as much as a running one, so it does not count as stopped. A start waits for its operation, since only that tells whether Azure has a machine.
- **What a stopped node costs is `CloudPool.StoppedHourly`.** At Azure that is the disk and the static address, which the node keeps. The budget sets both aside until the end of the day.
- **A disk gets the size that is billed.** Azure sells Standard SSDs in sizes of 32, 64, 128 GB and so on, and bills 100 GB as 128. The offer rounds up (`CloudBilledDiskGB`), so the quote, the machine and the budget agree.
- **Nodes at Azure install the tools of their layer** on plain Ubuntu. `images/` makes no images there.
- **The credentials are a service principal with the role in `azure-role.json`**, which lists only what the adapter calls. Azure cannot limit a role to resource groups by their name, so the documentation recommends a subscription for the nodes alone.
- **Each SDK module brings the API version it was made for**, and the adapter sets none itself: `armresources` for the resource groups (2025-04-01), `armdeployments` for the deployment of the template (2026-06-01), and `armcompute` for the machine (2026-04-01). Deployments have a module of their own because `armresources` 3.0.0 dropped them.

## Alternatives considered

- **Keep spreading over all accounts and only add Azure**: credits that expire at the same time are used evenly. It cannot express that one provider goes first, which is what was asked for; an empty `prefer` still does this.
- **Fill accounts strictly in the order of `cloud_pool.accounts`**: no new setting. Several accounts at one provider would no longer share, and existing lists were not written as an order.
- **Dynamic public addresses, which end with a stop**: they save half a cent per hour. They exist only for Azure's Basic addresses, which are retired.
- **Premium SSD**: faster in bursts. It costs twice as much, also while the machine is stopped.
- **One resource group for all nodes, with a role limited to it**: narrower credentials. Deleting a node would then mean deleting five resources in the right order, and a failure between them leaves some that cost money.
- **Staying at `armresources` 1 or 2, which still have the deployments**: one module fewer. New API versions and fixes come only to the newer majors.
- **Calling the machine's REST API without `armcompute`**: one dependency fewer. The signing, retries and polling of the operations would be ours.

## Consequences

- With the pool enabled, a configuration without `cloud_pool.accounts` can now spend Azure's daily budget once its credentials are stored.
- A list in `cloud_pool.accounts` with several providers no longer spreads across them unless `prefer` is empty.
- The default prices are for `eastus`. In a dearer region the pool refuses a type until `cloud_pool.types` names its price there.
- New Azure subscriptions have small quotas for cores. A refused node ends the attempt, and the pool goes on with the next account and leaves Azure alone for ten minutes.
- A client secret expires. Until a new one is stored, the daemon cannot destroy nodes at Azure.
- Transactions of Standard SSDs are billed and are in no sum.
- A new major of an SDK module can move the adapter to another API version, so its changelog and the specification of that version are read for the calls that `azure.go` makes.

## Verification

`TestCloudPoolPrefer` and `TestCloudBilledDiskGB` in `packages/protocol`, and `TestPoolPrefersProviders`, `TestStoppedAzureNodeKeepsItsAddress` and `TestAzureStopsAndStarts` in `packages/daemon/fleet/cloud`, run against fakes. `TestAzureCreateRequests` pins the requests that make a node, and `TestAzureDeploymentStates` what is read from a failed deployment; both pass unchanged with the SDK modules for the API versions of 2021 and with the present ones. The default prices were compared with Azure's public price list on 2026-12-29, and the names in the role with its documentation. **Nothing was run in an Azure subscription**: there were no credentials. The first use has to confirm the role, the present API versions, the template, a stop with a start, and the removal of the group.
