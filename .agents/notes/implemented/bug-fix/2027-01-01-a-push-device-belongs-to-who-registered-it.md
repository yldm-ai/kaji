# Agent Note: A push device belongs to who registered it

Status: implemented

## Problem

Clients without `daemon.manage` get the list of push devices with a name in place of each token, and could send that name back to remove the device. The daemon did not know which client had registered a device, so the name meant the same for everyone who reads the list.

## Decision

- The daemon keeps the principal that registered a device in `PushDevice.RegisteredBy`. What a client sends there is ignored, and only those who may manage the daemon read it.
- The name from the list removes a device only for the principal that registered it and for `daemon.manage`. Others get the usual "permission denied", which the apps say in their own words.
- The token itself removes a device for whoever has it, as before. Only the device and those who manage the daemon know it, and a device that was paired anew has another principal but the same token.
- A session that another computer passes on registers without an owner. That computer uses one session for all its devices with the same rights, so the principal does not tell them apart.

## Alternatives considered

- **`daemon.manage` for every removal**: a device could no longer remove itself.
- **The principal for the token too**: a device that was paired anew could neither remove nor replace its registration until somebody with more rights did.
- **The client ID in place of the principal**: the client chooses it, and it is another one after each start.

## Consequences

- Devices registered before this change have no owner. A client that may not manage the daemon removes them only by their token.
- A client that comes through another computer and may not manage the daemon cannot take the webhook it added off the list again.

## Verification

`TestPushDevicesOfOthersNeedDaemonManage` has two devices that only read, the owner and a session with limited rights. `TestPushTokensAreForManagers` covers the removal by token.
