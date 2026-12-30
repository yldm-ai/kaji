# Agent Note: Queued work reaches every cloud and every zone

Status: implemented

## Problem

On 2026-12-30 the fleet had room for 2 sessions, work was queued, and the pool created nothing useful:

- Credentials for Google Cloud, Azure and AWS were stored, but only `cloud.gcp` was in `config.yaml`, so the pool knew one account. Google Cloud's quotas for cores and disks were used up, and nothing came after it.
- One old pool node that had lost its agents refused the work for good. Placement took that as the answer of every further node and did not ask the pool at all.
- Only the adapter of Google Cloud went to another zone when one was full. AWS and Azure ended the attempt.

## Decision

- **Without `cloud_pool.accounts` the pool has the default account of Google Cloud, Azure and AWS**, in the order of [`cloud_pool.prefer`](2026-12-29-the-pool-works-with-azure-and-prefers-providers.md). The switch that lets money be spent is `cloud_pool.enabled`, with the budget of each account. A provider is left out by listing the others.
- **An account without credentials is held back like one that just failed.** It costs no attempt, and when no account is left the work is told so instead of waiting for a node that cannot come.
- **Only the newest ready pool node speaks for the next one** (`Manager.Newest`), and only about the work: what is wrong with that one machine, such as a missing agent or a taint, does not count.
- **Every adapter names the zones to go on with** (`Offer.Zones`) and says which refusals another zone may lift (`noCapacityError`). AWS lists the zones that offer the type. Azure has the zones 1, 2 and 3 in every region with zones. A used up quota holds for all zones, so it leads to the next account at once.
- **A zone can turn out to be full after the request.** Azure deploys a network first and fails minutes later (`Machine.Full`). What it made is destroyed and seen to be gone before the next zone is asked, since a resource group cannot be reused while it is deleted.
- **Work waits 5 minutes for a host that is only full**, whichever cap it is at.

## Alternatives considered

- **Add an account to the pool when somebody signs in to it**: the configuration would show it. A login would then write `config.yaml`, and logins from before would still be missing.
- **Ask all providers at once and keep the first machine**: faster when one is full. It costs up to three machines for one session.
- **Try other regions too**: more capacity. Prices, images and quotas differ by region, and the user approved one.
- **Pool nodes at Alibaba Cloud, Tencent Cloud and Volcengine**: the pool counts in USD and has to stop machines. These adapters give prices in CNY or none and cannot stop one, so `CloudPoolProviders` stays at three.

## Consequences

- Signing in to a provider for `kaji cloud create` now also lets an enabled pool spend its daily budget, 30 USD unless set. The note on [several accounts](2026-12-27-several-accounts-per-cloud-provider.md) had rejected that. The user asked for a pool over all providers, and the pool has to be enabled by hand.
- Named accounts still have to be listed.
- AWS credentials need `ec2:DescribeInstanceTypeOfferings` for the other zones. Without it the first refusal ends the attempt there.
- An Azure region without zones refuses each of them, which is a few requests more before the next provider.
- Moving on after a late refusal takes as long as Azure needs to delete a resource group.

## Verification

`TestPoolGrowsAtGCPThenAzureThenAWS`, `TestPoolSkipsAccountsWithoutCredentials`, `TestZoneThatIsFullLaterIsCleared` and `TestFullZoneIsNoOtherRefusal` in `packages/daemon/fleet/cloud`, and `TestCloudPoolCoversAllProvidersWhenOneIsConfigured` in `packages/protocol`, run against fakes. With this build a real daemon without cloud settings lists `gcp, azure, aws` in `kaji cloud pool`. **No node was created at a real cloud**: that needs this build and the stored credentials on the control computer, and costs money. The first use has to confirm the error codes of AWS and Azure for a full zone.
