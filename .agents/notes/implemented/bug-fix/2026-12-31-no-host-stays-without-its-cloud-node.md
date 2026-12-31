# Agent Note: No host stays without its cloud node

Status: implemented

## Problem

`cloud.Manager.drop` forgets a node in the store and removes its connected host afterwards. A daemon that ends in between, or whose host list cannot be written at that moment, keeps a `cloud-<id>` host for a machine that no longer exists. Nothing looked at it again: it stayed offline in every list of computers and in the control digest until somebody removed it by hand.

## Decision

`Manager.Start` removes each host that `Hosts.CloudHosts` lists and that has no record in `cloud_nodes`, before it drives any node, so that no host of a node that is only being added is taken for a leftover. `CloudHosts` lists the hosts with the prefix `cloud-` and leaves out those that another daemon told of (`FromFleet`), which that daemon removes itself. A host that cannot be read or removed is logged and does not keep the daemon from starting.

## Alternatives considered

- **Remove the host before the node is forgotten**: `destroy` already does, and `drop` could too. A failure to remove it would still leave it behind, and leftovers of earlier versions would stay.
- **Look for leftovers all the time**: it would have to tell a leftover from a host whose node is just being added, for a case that only comes from an interrupted daemon.

## Consequences

A leftover stays until the daemon starts again, which every update does.

## Verification

`TestStartRemovesHostsWithoutANode` in `packages/daemon/fleet/cloud` keeps the host of a live node and removes the other. `TestCloudHostsAreTheOwnOnes` in `packages/daemon/server` covers whose hosts are listed.
