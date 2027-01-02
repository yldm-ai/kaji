# Agent Note: AWS nodes have a policy, and keys of one account only

Status: implemented

## Problem

The policy of the IAM user whose key the daemon uses at AWS was written by hand, and nothing in the repository said what it needs. When the default types moved from `t3.large` to `c7i.2xlarge` and then to [`m7i.xlarge`](../feature/2026-12-30-cloud-nodes-have-four-cores.md), AWS refused them with `UnauthorizedOperation`, and [the pool went around that with other types](../feature/2026-12-30-queued-work-reaches-every-cloud.md) instead of getting what it is configured for.

A key also says nothing about its account. One of another AWS account was stored without a question, and its nodes were billed there.

## Decision

- **`packages/daemon/fleet/cloud/aws-nodes.yaml` is the policy**, a CloudFormation template that attaches it to an existing user. It lists what the adapter calls. Machines are created only with the types of the pool and the tag `kaji-node`, and only machines with that tag are started, stopped or destroyed.
- **A test compares its types with the pool's defaults**, so a new default type cannot leave the template behind. What is deployed in an account still has to be deployed again.
- **`cloud.aws.account_id` names the account that keys have to belong to.** The daemon asks `sts:GetCallerIdentity`, which needs no permission, at the login, for a quote and right before each request for a machine. Nothing is asked before a machine is stopped or destroyed: a wrong setting must not keep one running.
- **A refused key that is stored already is told once, as `auth.expired`.** The pool asks the next provider when a quote is refused, so until 2027-01-02 only a line in the log said that a provider was lost. It is told again after another login, or when a check passed meanwhile. STS out of reach is not told: it says nothing about the account.
- **The log says who stored credentials.** The key of the control computer was replaced on 2026-12-31, and nothing showed by whom.
- **A named account does not inherit the ID**, as it is usually another account.
- **The refusal of a type names the template.**

## Alternatives considered

- **Go back to `t3.large`**: works with the old policy. It has two cores, which are too few for builds.
- **Allow all machine types in the policy**: it would never be outdated. A daemon that was taken over could then create the most expensive machines, and the budget is only in the daemon.
- **The managed policies `AmazonEC2FullAccess`, `AmazonSSMReadOnlyAccess` and `AWSPriceListServiceFullAccess`**: nothing to deploy again, in every region. The key can then change everything in EC2, also machines that are not nodes. The documentation names them for an account that holds nodes only.
- **Show the account at the login instead of checking it**: no setting is needed. Nobody reads it when a script or an agent signs in, and a key that is replaced later goes unseen.
- **Remember the account of the first key**: no setting either. The first key can be the wrong one.

## Consequences

- With the setting, each creation is one request more, and it fails while STS cannot be reached.
- `ec2:AuthorizeSecurityGroupIngress` covers all security groups of the region: AWS has no condition on a group's name, and the groups that exist have no tag.
- The policy is for one region; another one needs a second stack.

## Verification

`TestOnlyTheConfiguredAccount`, `TestPoolTellsOfTheWrongAccount`, `TestAWSTellsItsAccount` and `TestAWSPolicyAllowsWhatThePoolCreates` in `packages/daemon/fleet/cloud`, `TestCloudAccountIDIsText` in `packages/daemon/config`, and `TestValidateCloudConfig` and `TestCloudAccounts` in `packages/protocol`, against fakes. `cfn-lint` accepts the template. **The template was not deployed**, and the computer that made this change has no credentials at AWS. The owner reported on 2026-12-31 that, with the three managed policies on the user, the control computer had 3 AWS nodes ready, while AWS refused more with `PendingVerification`.
